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

func applyUSDC(v bo.MerchantUSDCRefundPreview) bo.ApplySolRefund {
	return bo.ApplySolRefund{PaymentIdx: v.PaymentIdx, OrderNo: v.OrderNo, QuoteIdx: v.QuoteIdx, PrincipalUSDC: v.PrincipalUSDC, PrincipalUSD: v.PrincipalUSD, RefundUSDPerUSDC: v.RefundUSDPerUSDC, RefundUSDPerSOL: v.RefundUSDPerSOL, FeeCapSOL: v.NetworkFeeSOL, FeeCapUSD: v.FeeCapUSD, FundingCapSOL: v.FundingSOL, FundingCapUSD: v.FundingCapUSD, Reason: "duplicate purchase"}
}

func approveUSDC(t *testing.T, ctx context.Context, f merchantSolFixture, v bo.MerchantUSDCRefundPreview) {
	t.Helper()
	req := applyUSDC(v)
	bad := req
	bad.FundingCapSOL = ""
	if _, e := f.service.ApplySolRefund(ctx, bad); e == nil {
		t.Fatal("omitted funding consent")
	}
	bad = req
	bad.PrincipalUSDC = v.PaidUSDC
	if _, e := f.service.ApplySolRefund(ctx, bad); e == nil {
		t.Fatal("refunded original fee")
	}
	for range 2 {
		if _, e := f.service.ApplySolRefund(ctx, req); e != nil {
			t.Fatal(e)
		}
	}
	cmd := bo.ReviewSolRefund{RefundIdx: v.QuoteIdx, PaymentIdx: v.PaymentIdx, ExpectedState: bo.RefundPending, Decision: bo.Approve, Reason: "verified original USDC payer"}
	if _, e := f.service.ReviewSolRefund(ctx, bo.Actor{Realm: bo.Super}, cmd); e != nil {
		t.Fatal(e)
	}
}

func TestMerchantUSDCRefund(t *testing.T) {
	for _, scenario := range []string{"existing", "rebuild", "restored", "retry", "platform"} {
		t.Run(scenario, func(t *testing.T) {
			merchantSolFixtureRounds(t, false, false, chainassets.SolanaDevnetUSDC, "_u"+scenario[:3], 1, "100", func(f merchantSolFixture, t *testing.T, ctx context.Context, n int) {
				f.checkOrder(t, ctx, n)
				ctx = merchantRefundContext(t, ctx, f)
				original := merchantRefundRPC(t, f, 5000)
				chain := refundPricing(t, original.endpoint, original.treasury, original.recipient, "2000")
				o, e := f.service.FindOrder(ctx, "book-1")
				if e != nil {
					t.Fatal(e)
				}
				if asset, e := f.service.MerchantSolanaRefundAsset(ctx, chain, o); e != nil || asset != chainassets.SolanaDevnetUSDC {
					t.Fatal(asset, e)
				}
				if _, e = f.service.PreviewMerchantSolRefund(ctx, chain, o.OrderNo); e == nil {
					t.Fatal("native refund for USDC payment")
				}
				preview := func() bo.MerchantUSDCRefundPreview {
					t.Helper()
					v, e := f.service.PreviewMerchantUSDCRefund(ctx, chain, o.OrderNo)
					if e != nil {
						t.Fatal(e)
					}
					return v
				}
				for _, fault := range []string{"missing", "short", "foreign", "insufficient"} {
					original.mode.Store(fault)
					if _, e = f.service.PreviewMerchantUSDCRefund(ctx, chain, o.OrderNo); e == nil {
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
				if v.QuoteIdx == "" || v.PrincipalUSDC != "0.01031" || v.PaidUSDC != "0.01134" || v.OriginalFeeUSDC != "0.00103" || v.PrincipalValueUSD != "0.0104131" || v.FeeCapUSD != "0.01" || v.RefundUSDPerSOL != "2000" || v.RefundUSDPerUSDC != "1.01" || (v.FundingCapUSD == "1.50") != create {
					t.Fatal(v)
				}
				bad := applyUSDC(v)
				bad.RefundUSDPerUSDC = "1"
				if _, e = f.service.ApplySolRefund(ctx, bad); e == nil {
					t.Fatal("accepted changed USDC rate")
				}
				approveUSDC(t, ctx, f, v)
				net, node := refundRPC(t, chainassets.DepositPreview{AssetID: f.asset, FeePayer: original.treasury, Recipient: original.recipient, WalletAddress: original.source})
				node.principal.Store(10310)
				node.fee.Store(5000)
				node.funding.Store(754475)
				node.missingATA.Store(create)
				exec := f.service.SolPayouts()
				idx := v.QuoteIdx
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
				for range 2 {
					r, e = exec.Advance(ctx, net, idx, sig, scenario == "restored")
					if e != nil || r.ChargedFundingUsd.StringFixed(2) != wantStorage {
						t.Fatal(r.State, r.ChargedFundingUsd, e)
					}
					verifySolRefundSettlement(t, f, r, wantBalance, wantFee)
				}
				if _, e = f.service.ApplySolRefund(ctx, applyUSDC(v)); e != nil || node.submits.Load() != 1 {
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
	withMerchantSolFixture(t, true, false, chainassets.SolanaDevnetUSDC, "_ret", func(f merchantSolFixture, t *testing.T, ctx context.Context, n int) {
		if e := testRun.Record("redis", "rate:"+f.ns+":chain_assets:query:merchant:1"); e != nil {
			t.Fatal(e)
		}
		ctx = merchantRefundContext(t, ctx, f)
		f.checkOrderATA(t, ctx, n, false)
		mustExec(t, f.db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
		v, e := f.service.PreviewMerchantUSDCRefund(ctx, f.chain, "book-1")
		if e != nil || v.QuoteIdx == "" || v.NetworkFeeSOL != "0.000005" || v.FundingSOL != "0" || v.PrincipalUSDC != "0.01031" || v.EstimatedDebitUSD != "0.01" {
			t.Fatal(v, e)
		}
		approveUSDC(t, ctx, f, v)
		exec := f.service.SolPayouts()
		r, e := exec.Sign(ctx, f.chain, v.QuoteIdx, "", f.sponsor, 5000)
		if e != nil {
			t.Fatal(e)
		}
		sig := r.PayoutSignature
		t.Logf("original=%s refund=%s principal_usdc_atoms=%d", r.PaymentSignature, sig, r.PrincipalUsdcAtoms)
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
