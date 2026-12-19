//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (n *merchantRefundNode) tokenReceipt(wire []byte, fault string) any {
	type fields = map[string]any
	mint := n.mint
	if fault == "wrong-receipt-mint" {
		mint = chainassets.DevnetUSDCMint
	}
	balance := func(index int, owner string, amount int) fields {
		return fields{"accountIndex": index, "owner": owner, "mint": mint, "programId": solanaspl.Program, "uiTokenAmount": fields{"amount": strconv.Itoa(amount), "decimals": 6}}
	}
	amount := n.gross
	if fault == "short" {
		amount--
	}
	prior := 0
	pre := []fields{balance(3, n.source, n.gross)}
	if n.mint == liveTestUSDTMint {
		// The original payee opened its own account before the idempotent create landed.
		prior = 754475
		pre = append(pre, balance(2, n.recipient, 0))
	}
	meta := fields{"err": nil, "fee": 10000,
		"preBalances": []int{3000000, 1, prior, 1, 1, 1, 1, 1, 1, 1}, "postBalances": []int{2235525 + prior, 1, 754475, 1, 1, 1, 1, 1, 1, 1},
		"preTokenBalances": pre, "postTokenBalances": []fields{balance(3, n.source, 0), balance(2, n.recipient, amount)}}
	return fields{"slot": 123, "transaction": []string{base64.StdEncoding.EncodeToString(wire), "base64"}, "meta": meta}
}

func (n *merchantRefundNode) tokenAccounts(fault string) any {
	type fields = map[string]any
	mint := n.mint
	if fault == "wrong-account-mint" {
		mint = chainassets.DevnetUSDCMint
	}
	account := func(owner, amount string) any {
		return fields{"owner": solanaspl.Program, "data": fields{"parsed": fields{"type": "account", "info": fields{"owner": owner, "mint": mint, "state": "initialized", "tokenAmount": fields{"amount": amount, "decimals": 6}}}}}
	}
	dst := account(n.source, "0")
	src := account(n.treasury, strconv.Itoa(n.principal))
	switch fault {
	case "rebuild":
		dst = nil
	case "foreign":
		dst = account(n.treasury, "0")
	case "insufficient":
		src = account(n.treasury, strconv.Itoa(n.principal-1))
	case "prefunded":
		dst = fields{"owner": solanaspl.SystemProgram, "executable": false, "space": 0, "lamports": 250000}
	}
	return fields{"context": fields{"slot": 1000}, "value": []any{src, dst}}
}

func (n *merchantRefundNode) checkTokenMessage(t *testing.T, raw []byte, fault string) {
	t.Helper()
	tr, e := solanaspl.New(n.treasury, n.source, n.mint, strconv.Itoa(n.principal), fault == "rebuild" || fault == "prefunded")
	if e != nil {
		t.Error(e)
		return
	}
	want, e := tr.Message(refundTestHash)
	if e != nil || !bytes.Equal(raw, want) {
		t.Error("wrong mint, ATA, amount or reserve instruction", e)
	}
}

func applyTokenRefund(v bo.MerchantTokenRefundPreview) bo.ApplySolRefund {
	return bo.ApplySolRefund{BalanceUSD: v.BalanceUSD, PaymentIdx: v.PaymentIdx, OrderNo: v.OrderNo, QuoteIdx: v.QuoteIdx, TokenAssetID: v.AssetID, PrincipalToken: v.PrincipalToken, PrincipalUSD: v.PrincipalUSD, RefundUSDPerToken: v.RefundUSDPerToken, RefundUSDPerSOL: v.RefundUSDPerSOL, FeeCapSOL: v.NetworkFeeSOL, FeeCapUSD: v.FeeCapUSD, FundingCapSOL: v.FundingSOL, FundingCapUSD: v.FundingCapUSD, Reason: "duplicate purchase"}
}

func approveTokenRefund(t *testing.T, ctx context.Context, f merchantSolFixture, v bo.MerchantTokenRefundPreview) {
	t.Helper()
	req := applyTokenRefund(v)
	bad := req
	bad.FundingCapSOL = ""
	if _, e := f.service.ApplySolRefund(ctx, bad); e == nil {
		t.Fatal("omitted funding consent")
	}
	bad = req
	bad.PrincipalToken = v.PaidToken
	if _, e := f.service.ApplySolRefund(ctx, bad); e == nil {
		t.Fatal("refunded original fee")
	}
	for range 2 {
		if _, e := f.service.ApplySolRefund(ctx, req); e != nil {
			t.Fatal(e)
		}
	}
	cmd := bo.ReviewSolRefund{RefundIdx: v.QuoteIdx, PaymentIdx: v.PaymentIdx, ExpectedState: bo.RefundPending, Decision: bo.Approve, Reason: "verified original token payer"}
	if _, e := f.service.ReviewSolRefund(ctx, bo.Actor{Realm: bo.Super}, cmd); e != nil {
		t.Fatal(e)
	}
}

func TestMerchantUSDCRefund(t *testing.T) {
	checkMerchantTokenRefund(t, chainassets.SolanaDevnetUSDC)
}

func TestMerchantTestUSDTRefund(t *testing.T) {
	checkMerchantTokenRefund(t, merchantTestUSDT)
}

func (f *merchantSolFixture) enableTokenRefund(t *testing.T) {
	t.Helper()
	s, err := newMerchantFixtureService(sqlx.NewSqlConnFromDB(f.db), f.tx, f.users, f.client, f.ns, f.ledger, bo.Config{DevnetTestUSDTRefunds: true})
	if err != nil {
		t.Fatal(err)
	}
	f.service = s
}

func checkMerchantTokenRefund(t *testing.T, assetID string) {
	t.Helper()
	mint, principal, gross, spent, rate, value := "", "0.01031", "0.01134", "0.00103", "1.01", "0.0104131"
	var atoms int64 = 10310
	quote := (*bo.Service).PreviewMerchantUSDCRefund
	if assetID == merchantTestUSDT {
		mint, principal, gross, spent, rate, value = liveTestUSDTMint, "0.010205", "0.011225", "0.00102", "1.02", "0.0104091"
		atoms = 10205
		quote = (*bo.Service).PreviewMerchantTestUSDTRefund
	}
	for _, scenario := range []string{"existing", "rebuild", "restored", "retry", "platform"} {
		t.Run(scenario, func(t *testing.T) {
			merchantSolFixtureRounds(t, false, false, assetID, "_u"+scenario[:3], 1, "100", func(f merchantSolFixture, t *testing.T, ctx context.Context, n int) {
				f.checkOrder(t, ctx, n)
				ctx = merchantRefundContext(t, ctx, f)
				original := merchantRefundRPC(t, f, 5000)
				chain := refundPricingWithMint(t, original.endpoint, original.treasury, original.recipient, "2000", mint)
				readOnly := f.service
				if assetID == merchantTestUSDT {
					f.enableTokenRefund(t)
				}
				o, e := f.service.FindOrder(ctx, "book-1")
				if e != nil {
					t.Fatal(e)
				}
				if asset, e := f.service.MerchantSolanaRefundAsset(ctx, chain, o); e != nil || asset != assetID {
					t.Fatal(asset, e)
				}
				if _, e = f.service.PreviewMerchantSolRefund(ctx, chain, o.OrderNo); e == nil {
					t.Fatal("native refund for token payment")
				}
				preview := func() bo.MerchantTokenRefundPreview {
					t.Helper()
					v, e := quote(f.service, ctx, chain, o.OrderNo)
					if e != nil {
						t.Fatal(e)
					}
					return v
				}
				for _, fault := range []string{"missing", "short", "foreign", "insufficient"} {
					original.mode.Store(fault)
					if _, e = quote(f.service, ctx, chain, o.OrderNo); e == nil {
						t.Fatal("accepted", fault)
					}
				}
				original.mode.Store("prefunded")
				if v := preview(); v.QuoteIdx != "" || v.FundingSOL != "0.000504475" || v.ShortfallUSD != "1.01" {
					t.Fatal(v)
				}
				mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=2")
				mustExec(t, f.db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
				create := scenario == "rebuild" || scenario == "restored"
				original.mode.Store("normal")
				if create {
					original.mode.Store("rebuild")
				}
				v := preview()
				if !v.ExecutionEnabled || v.AssetID != assetID || v.QuoteIdx == "" || v.PrincipalToken != principal || v.PaidToken != gross || v.OriginalFeeToken != spent || v.PrincipalValueUSD != value || v.FeeCapUSD != "0.01" || v.RefundUSDPerSOL != "2000" || v.RefundUSDPerToken != rate || (v.FundingCapUSD == "1.50") != create {
					t.Fatal(v)
				}
				bad := applyTokenRefund(v)
				bad.RefundUSDPerToken = "1"
				if _, e = f.service.ApplySolRefund(ctx, bad); e == nil {
					t.Fatal("accepted changed token rate")
				}
				if assetID == merchantTestUSDT {
					if _, e = readOnly.ApplySolRefund(ctx, applyTokenRefund(v)); e == nil {
						t.Fatal("read-only instance accepted executable quote")
					}
					bad = applyTokenRefund(v)
					bad.TokenAssetID = chainassets.SolanaDevnetUSDC
					if _, e = f.service.ApplySolRefund(ctx, bad); e == nil {
						t.Fatal("wrong token consent")
					}
				}
				approveTokenRefund(t, ctx, f, v)
				net, node := refundRPC(t, chainassets.DepositPreview{AssetID: f.asset, FeePayer: original.treasury, Recipient: original.recipient, WalletAddress: original.source})
				node.principal.Store(atoms)
				node.fee.Store(5000)
				node.funding.Store(754475)
				node.missingATA.Store(create)
				exec := f.service.SolPayouts()
				idx := v.QuoteIdx
				if assetID == merchantTestUSDT {
					changed := refundPricingWithMint(t, original.endpoint, original.treasury, original.recipient, "2000", original.source)
					if _, e = exec.SignWithFundingLimit(ctx, changed, idx, "", f.sponsor, 5000, 754475); e == nil {
						t.Fatal("signed after mint rotation")
					}
				}
				if create {
					if _, e = exec.Sign(ctx, net, idx, "", f.sponsor, 5000); e == nil {
						t.Fatal("ignored operator reserve ceiling")
					}
				}
				r, e := exec.SignWithFundingLimit(ctx, net, idx, "", f.sponsor, 5000, 754475)
				if e != nil {
					t.Fatal(e)
				}
				wantBalance, wantFee, wantStorage := "1.98", "0.01", "0.00"
				switch scenario {
				case "restored":
					node.restoredATA.Store(true)
				case "rebuild":
					wantBalance, wantStorage = "0.48", "1.50"
				case "retry", "platform":
					old := r.PayoutSignature
					node.failedSig.Store(old)
					r, e = exec.Advance(ctx, net, idx, old, true)
					if e != nil || r.State != bo.SolRefundFeeReview {
						t.Fatal("no failure proof", r.State, e)
					}
					decision := bo.SolRefundDecision{Bearer: bo.SolFeeMerchant, Operator: "test", Reason: "ordinary failure"}
					wantAdded := "0.01"
					wantBalance, wantFee, wantStorage = "0.47", "0.02", "1.50"
					if scenario == "platform" {
						decision.Bearer, decision.Reason = bo.SolFeePlatform, "platform error"
						wantBalance, wantFee, wantAdded = "0.48", "0.01", "0.00"
					}
					if _, e = exec.Assess(ctx, idx, old, decision); e != nil {
						t.Fatal(e)
					}
					node.block.Store(refundBlock{refundHash(1100), 1100, 850})
					node.missingATA.Store(true)
					q, e := f.service.PreviewSolRefundFee(ctx, net, o.OrderNo)
					if e != nil || q.AddedFundingUSD != "1.50" || q.AddedUSD != wantAdded || q.QuoteIdx == "" {
						t.Fatal(q, e)
					}
					bad := q.SolRefundFeeConsent
					bad.AddedFundingUSD = ""
					if _, e = f.service.AuthorizeSolRefundFee(ctx, o.OrderNo, bad); e == nil {
						t.Fatal("accepted absent reserve increase")
					}
					for range 2 {
						if _, e = f.service.AuthorizeSolRefundFee(ctx, o.OrderNo, q.SolRefundFeeConsent); e != nil {
							t.Fatal(e)
						}
					}
					r, e = exec.SignWithFundingLimit(ctx, net, idx, old, f.sponsor, 5000, 754475)
					if e != nil || r.PayoutSignature == old {
						t.Fatal(e)
					}
				}
				sig := r.PayoutSignature
				if _, e = exec.Advance(ctx, net, idx, sig, false); !errors.Is(e, chainsend.ErrOutcomeUnknown) {
					t.Fatal(e)
				}
				if assetID == merchantTestUSDT && scenario == "existing" {
					// A keyless recovery process can follow an already signed refund after the mint changes.
					net = refundPricingWithMint(t, node.url, original.treasury, original.recipient, "2000", original.source)
				}
				for range 2 {
					r, e = exec.Advance(ctx, net, idx, sig, scenario == "restored")
					if e != nil || r.ChargedFundingUsd.StringFixed(2) != wantStorage {
						t.Fatal(r.State, r.ChargedFundingUsd, e)
					}
					verifySolRefundSettlement(t, f, r, wantBalance, wantFee)
					if r.AssetId != assetID || r.PrincipalTokenAtoms != atoms || r.UsdPerToken != rate {
						t.Fatal("lost refund terms")
					}
					if assetID == merchantTestUSDT {
						var correct bool
						e = f.db.QueryRow(`SELECT asset_id=? AND mint=? AND token_atoms=? AND recipient=? FROM solana_payout WHERE signature=?`, assetID, mint, atoms, original.source, sig).Scan(&correct)
						if e != nil || !correct {
							t.Fatal("wrong test token payout", e)
						}
					}
				}
				if _, e = f.service.ApplySolRefund(ctx, applyTokenRefund(v)); e != nil || node.submits.Load() != 1 {
					t.Fatal("replay", e)
				}
			})
		})
	}
}

// One real purchase and refund, confined to the original 6.5 Devnet collector.
func TestMerchantUSDCRefundDevnetExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_USDC_REFUND_EXECUTE") != "1" {
		t.Skip("explicit testnet USDC purchase and refund required")
	}
	if os.Getenv("DEXWALLET_TEST_MERCHANT_USDC_RECIPIENT") != "BS8ixAGFJDWJT5i92GSUw5zWt1x2TtENQG4HTQaHMkvr" {
		t.Fatal("dedicated existing merchant collector required")
	}
	checkMerchantTokenDevnetRefund(t, chainassets.SolanaDevnetUSDC)
}

func TestMerchantTestUSDTRefundDevnetExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_TEST_USDT_REFUND_EXECUTE") != "1" {
		t.Skip("explicit testnet project token purchase and refund required")
	}
	if os.Getenv("DEXWALLET_TEST_MERCHANT_TEST_USDT_RECIPIENT") != "BS8ixAGFJDWJT5i92GSUw5zWt1x2TtENQG4HTQaHMkvr" {
		t.Fatal("dedicated existing merchant collector required")
	}
	checkMerchantTokenDevnetRefund(t, merchantTestUSDT)
}

func checkMerchantTokenDevnetRefund(t *testing.T, asset string) {
	t.Helper()
	withMerchantSolFixture(t, true, false, asset, "_ret", func(f merchantSolFixture, t *testing.T, ctx context.Context, n int) {
		if e := testRun.Record("redis", "rate:"+f.ns+":chain_assets:query:merchant:1"); e != nil {
			t.Fatal(e)
		}
		ctx = merchantRefundContext(t, ctx, f)
		f.checkOrderATA(t, ctx, n, false)
		mustExec(t, f.db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
		principal := "0.01031"
		quote := (*bo.Service).PreviewMerchantUSDCRefund
		if asset == merchantTestUSDT {
			f.enableTokenRefund(t)
			principal = "0.010205"
			quote = (*bo.Service).PreviewMerchantTestUSDTRefund
		}
		v, e := quote(f.service, ctx, f.chain, "book-1")
		if e != nil || v.QuoteIdx == "" || v.NetworkFeeSOL != "0.000005" || v.FundingSOL != "0" || v.PrincipalToken != principal || v.AssetID != asset || v.EstimatedDebitUSD != "0.01" {
			t.Fatal(v, e)
		}
		approveTokenRefund(t, ctx, f, v)
		exec := f.service.SolPayouts()
		r, e := exec.Sign(ctx, f.chain, v.QuoteIdx, "", f.sponsor, 5000)
		if e != nil {
			t.Fatal(e)
		}
		sig := r.PayoutSignature
		t.Logf("original=%s refund=%s principal_token_atoms=%d asset=%s", r.PaymentSignature, sig, r.PrincipalTokenAtoms, r.AssetId)
		for {
			r, e = exec.Advance(ctx, f.chain, v.QuoteIdx, sig, false)
			if e != nil && !errors.Is(e, chainreceipt.ErrUnconfirmed) && !errors.Is(e, chainsend.ErrOutcomeUnknown) {
				t.Fatal(e)
			}
			if r.State != bo.SolRefundPaying {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(2 * time.Second):
			}
		}
		verifySolRefundSettlement(t, f, r, "0.00", "0.00")
		again, e := exec.Advance(ctx, f.chain, v.QuoteIdx, sig, false)
		if e != nil || again.VoucherId != r.VoucherId || again.MerchantLamports != 5000 || !again.ChargedFundingUsd.IsZero() {
			t.Fatal("recovery differs", e)
		}
		t.Logf("state=%s voucher=%d fee_lamports=%d", again.State, again.VoucherId.Int64, again.MerchantLamports)
	})
}
