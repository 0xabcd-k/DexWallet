//go:build integration

package integration

import (
	"context"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func TestMerchantTestUSDTRefundPreview(t *testing.T) {
	merchantSolFixtureRounds(t, false, false, merchantTestUSDT, "_prev", 1, "100", func(f merchantSolFixture, t *testing.T, ctx context.Context, n int) {
		f.checkOrder(t, ctx, n)
		ctx = merchantRefundContext(t, ctx, f)
		rpc := merchantRefundRPC(t, f, 5000)
		network := func(mint string) *chainassets.Service {
			return refundPricingWithMint(t, rpc.endpoint, rpc.treasury, rpc.recipient, "2000", mint)
		}
		chain := network(liveTestUSDTMint)
		o, err := f.service.FindOrder(ctx, "book-1")
		if err != nil {
			t.Fatal(err)
		}
		if asset, e := f.service.MerchantSolanaRefundAsset(ctx, chain, o); e != nil || asset != merchantTestUSDT {
			t.Fatal(asset, e)
		}
		for _, mint := range []string{"", rpc.source} {
			other := network(mint)
			if asset, e := f.service.MerchantSolanaRefundAsset(ctx, other, o); e != nil || asset != "" {
				t.Fatal("wrong mint offered", asset, e)
			}
			if _, e := f.service.PreviewMerchantTestUSDTRefund(ctx, other, o.OrderNo); e == nil {
				t.Fatal("quoted with different mint")
			}
		}
		if _, e := f.service.PreviewMerchantUSDCRefund(ctx, chain, o.OrderNo); e == nil {
			t.Fatal("USDC refund for test USDT")
		}
		if _, e := f.service.PreviewMerchantSolRefund(ctx, chain, o.OrderNo); e == nil {
			t.Fatal("native refund for test USDT")
		}
		for _, fault := range []string{"missing", "short", "foreign", "insufficient", "wrong-receipt-mint", "wrong-account-mint"} {
			rpc.mode.Store(fault)
			if _, e := f.service.PreviewMerchantTestUSDTRefund(ctx, chain, o.OrderNo); e == nil {
				t.Fatal("accepted", fault)
			}
		}
		for _, tc := range []struct{ mode, funding, usd string }{{"normal", "0", "0"}, {"prefunded", "0.000504475", "1.00895"}, {"rebuild", "0.000754475", "1.50895"}} {
			rpc.mode.Store(tc.mode)
			v, e := f.service.PreviewMerchantTestUSDTRefund(ctx, chain, o.OrderNo)
			if e != nil || v.AssetID != merchantTestUSDT || v.PaidToken != "0.011225" || v.OriginalFeeToken != "0.00102" || v.PrincipalToken != "0.010205" || v.OriginalUSDPerToken != "0.98" || v.RefundUSDPerToken != "1.02" || v.PrincipalValueUSD != "0.0104091" || v.RefundUSDPerSOL != "2000" || v.NetworkFeeSOL != "0.000005" || v.NetworkFeeUSD != "0.01" || v.FundingSOL != tc.funding || v.FundingUSD != tc.usd {
				t.Fatal(tc.mode, v, e)
			}
		}
		var unchanged bool
		err = f.db.QueryRow(`SELECT balance_usd=0.01 AND refund_held_usd=0 AND NOT EXISTS(SELECT 1 FROM merchant_sol_refund)
 AND NOT EXISTS(SELECT 1 FROM solana_payout) FROM merchant_payable WHERE merchant_id=1`).Scan(&unchanged)
		if err != nil || !unchanged {
			t.Fatal("preview changed merchant funds or created a refund", err)
		}
	})
}
