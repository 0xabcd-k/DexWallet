//go:build integration

package integration

import (
	"context"
	"errors"
	"strings"
	"testing"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
)

func TestMerchantCombinedUSDCRefund(t *testing.T) {
	checkCombinedTokenRefund(t, chainassets.SolanaDevnetUSDC)
}

func TestMerchantCombinedTestUSDTRefund(t *testing.T) {
	checkCombinedTokenRefund(t, merchantTestUSDT)
}

func checkCombinedTokenRefund(t *testing.T, asset string) {
	t.Helper()
	preview := (*bo.Service).PreviewMerchantUSDCRefund
	config := bo.Config{DevnetCombinedUSDCRefunds: true}
	other := bo.Config{DevnetCombinedSOLRefunds: true, DevnetTestUSDTRefunds: true}
	atoms, gross := 20619, 39175
	principal, spent, paid, rate, mint := "0.020619", "0.018556", "0.039175", "1.01", ""
	if asset == merchantTestUSDT {
		preview = (*bo.Service).PreviewMerchantTestUSDTRefund
		config = bo.Config{DevnetCombinedTestUSDTRefunds: true}
		other.DevnetCombinedUSDCRefunds = true
		atoms, gross = 20409, 38776
		principal, spent, paid, rate, mint = "0.020409", "0.018367", "0.038776", "1.02", liveTestUSDTMint
	}
	for _, tc := range []struct {
		name, held, storage, remaining string
	}{
		{"existing", "0.04", "0.00", "1.96"},
		{"rebuild", "1.54", "1.50", "0.46"},
		{"restored", "1.54", "0.00", "1.96"},
		{"retry", "0.04", "1.50", "0.45"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withMerchantSolFixture(t, false, false, asset, "_"+tc.name, func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
				f.checkCombined(t, ctx, "", true)
				ctx = merchantRefundContext(t, ctx, f)
				original := merchantRefundRPCWithAmounts(t, f, 5000, atoms, gross, false)
				chain := refundPricingWithMint(t, original.endpoint, original.treasury, original.recipient, "2000", mint)
				readOnly := f.combinedRefundService(t, other)
				f.service = f.combinedRefundService(t, config)
				order, err := f.service.FindOrder(ctx, "combined")
				if err != nil {
					t.Fatal(err)
				}
				if a, e := f.service.MerchantSolanaRefundAsset(ctx, chain, order); e != nil || a != f.asset {
					t.Fatal("refund route", a, e)
				}
				if _, e := f.service.PreviewMerchantSolRefund(ctx, chain, "combined"); e == nil {
					t.Fatal("native route for token")
				}
				if asset == merchantTestUSDT && tc.name == "existing" {
					if _, e := f.service.PreviewMerchantUSDCRefund(ctx, chain, "combined"); e == nil {
						t.Fatal("USDC quote for original test mint")
					}
					for _, fault := range []string{"wrong-receipt-mint", "wrong-account-mint"} {
						original.mode.Store(fault)
						if _, e := preview(f.service, ctx, chain, "combined"); e == nil {
							t.Fatal("accepted", fault)
						}
					}
				}
				original.mode.Store("rebuild")
				v, err := preview(f.service, ctx, chain, "combined")
				if err != nil || v.QuoteIdx != "" || v.ShortfallUSD != "1.51" || v.EstimatedDebitUSD != "1.54" {
					t.Fatal("insufficient reserve", v, err)
				}
				mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=2")
				mustExec(t, f.db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
				create := tc.name == "rebuild" || tc.name == "restored"
				if !create {
					original.mode.Store("normal")
				}
				disabled, err := preview(readOnly, ctx, chain, "combined")
				if err != nil || disabled.ExecutionEnabled || disabled.QuoteIdx != "" || disabled.BalanceUSD != "0.01" || disabled.EstimatedDebitUSD != tc.held {
					t.Fatal("wrong refund flag enabled token execution", disabled, err)
				}
				v, err = preview(f.service, ctx, chain, "combined")
				if err != nil || v.QuoteIdx == "" || !v.ExecutionEnabled || v.BalanceUSD != "0.01" || v.AssetID != asset || v.PrincipalToken != principal || v.OriginalFeeToken != spent ||
					v.PaidToken != paid || v.PrincipalUSD != "0.02" || v.RefundUSDPerSOL != "2000" || v.RefundUSDPerToken != rate || v.EstimatedDebitUSD != tc.held || (v.FundingCapUSD == "1.50") != create {
					t.Fatal("unexpected terms", v, err)
				}
				in := applyTokenRefund(v)
				if _, err = readOnly.ApplySolRefund(ctx, in); err == nil {
					t.Fatal("token authorization under the wrong flag")
				}
				bad := in
				bad.BalanceUSD = ""
				if _, err = f.service.ApplySolRefund(ctx, bad); err == nil {
					t.Fatal("omitted USD principal")
				}
				if asset == merchantTestUSDT {
					bad = in
					bad.TokenAssetID = chainassets.SolanaDevnetTestUSDTPrefix + original.source
					if _, err = f.service.ApplySolRefund(ctx, bad); err == nil {
						t.Fatal("accepted a different test mint")
					}
				}
				approveTokenRefund(t, ctx, f, v)
				f.checkSplitRefund(t, "0.99", "2", tc.held, 0)
				net, node := refundRPC(t, chainassets.DepositPreview{AssetID: f.asset, FeePayer: original.treasury, WalletAddress: original.source, Recipient: original.recipient})
				node.principal.Store(int64(atoms))
				node.fee.Store(5000)
				node.funding.Store(754475)
				node.missingATA.Store(create)
				exec := f.service.SolPayouts()
				if asset == merchantTestUSDT && tc.name == "existing" {
					changed := refundPricingWithMint(t, original.endpoint, original.treasury, original.recipient, "2000", original.source)
					if _, err = exec.Sign(ctx, changed, v.QuoteIdx, "", f.sponsor, 5000); err == nil {
						t.Fatal("signed after test mint change")
					}
				}
				r, err := exec.SignWithFundingLimit(ctx, net, v.QuoteIdx, "", f.sponsor, 5000, 754475)
				if err != nil {
					t.Fatal(err)
				}
				node.restoredATA.Store(tc.name == "restored")
				held, fee := tc.held, "0.01"
				if tc.name == "retry" {
					// An ordinary failed attempt uses the original Gas budget.
					// The payer closes the ATA before retry, so both caps need consent.
					old := r.PayoutSignature
					node.failedSig.Store(old)
					r, err = exec.Advance(ctx, net, v.QuoteIdx, old, true)
					if err != nil || r.State != bo.SolRefundFeeReview {
						t.Fatal("failed attempt", r.State, err)
					}
					if _, err = exec.Assess(ctx, v.QuoteIdx, old, bo.SolRefundDecision{Bearer: bo.SolFeeMerchant, Operator: "test", Reason: "ordinary failure"}); err != nil {
						t.Fatal(err)
					}
					node.block.Store(refundBlock{refundHash(1100), 1100, 850})
					node.missingATA.Store(true)
					f.checkSplitRefund(t, "0.99", "2", held, 0)
					q, e := f.service.PreviewSolRefundFee(ctx, net, order.OrderNo)
					if e != nil || q.AddedUSD != "0.01" || q.AddedFundingUSD != "1.50" || q.QuoteIdx == "" {
						t.Fatal("retry authorization", q, e)
					}
					if _, err = f.service.AuthorizeSolRefundFee(ctx, order.OrderNo, q.SolRefundFeeConsent); err != nil {
						t.Fatal(err)
					}
					held, fee = "1.55", "0.02"
					f.checkSplitRefund(t, "0.99", "2", held, 0)
					r, err = exec.SignWithFundingLimit(ctx, net, v.QuoteIdx, old, f.sponsor, 5000, 754475)
					if err != nil || r.PayoutSignature == old {
						t.Fatal("retry signature", err)
					}
				}
				sig := r.PayoutSignature
				if _, err = exec.Advance(ctx, net, v.QuoteIdx, sig, false); !errors.Is(err, chainsend.ErrOutcomeUnknown) {
					t.Fatal("unconfirmed", err)
				}
				f.checkSplitRefund(t, "0.99", "2", held, 0)
				reopened, err := bo.NewDevnetSolPayouts(f.db, strings.Repeat("i", 32))
				if err != nil {
					t.Fatal(err)
				}
				if asset == merchantTestUSDT && tc.name == "existing" {
					// An already signed transaction is still reconciled against its original mint.
					net = refundPricingWithMint(t, node.url, original.treasury, original.recipient, "2000", original.source)
				}
				for range 2 {
					r, err = reopened.Advance(ctx, net, v.QuoteIdx, sig, true)
					if err != nil || r.State != bo.RefundCompleted || r.ChargedFundingUsd.StringFixed(2) != tc.storage || r.ChargedFeeUsd.Decimal.StringFixed(2) != fee ||
						r.AssetId != asset || r.PrincipalTokenAtoms != int64(atoms) || node.submits.Load() != 1 {
						t.Fatal("recovery", r.State, r.ChargedFundingUsd, err)
					}
					f.checkSplitRefund(t, "1", tc.remaining, "0", 1)
				}
			})
		})
	}
}
