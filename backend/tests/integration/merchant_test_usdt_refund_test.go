//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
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

func TestMerchantTokenRefundMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "token_refund_downgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(103); err != nil {
		t.Fatal(err)
	}
	seedBaseMerchant(t, db)
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
 VALUES(1,'book','Shop','Book',0.01,15,'chain',?,'https://example.test','paid',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE)`, strings.Repeat("b", 32))
	mustExec(t, db, `INSERT INTO merchant_sol_refund(order_id,previous_id,state,payment_signature,sender,recipient,principal_lamports,
 principal_usdc_atoms,usd_per_usdc,fee_cap_lamports,usd_per_sol,principal_usd,fee_cap_usd,funding_cap_lamports,funding_cap_usd,expires_at)
 VALUES(1,0,'quoted','signature','platform','payer',5000,0,'',5000,'2000',0.01,0.01,0,0,UTC_TIMESTAMP(6)+INTERVAL 1 MINUTE),
 (1,0,'quoted','signature','platform','payer',0,10310,'1.01',5000,'2000',0.01,0.01,754475,1.50,UTC_TIMESTAMP(6)+INTERVAL 1 MINUTE)`)
	for _, version := range []uint{104, 103, 104} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(err)
		}
		query := `SELECT COUNT(*) FROM merchant_sol_refund WHERE
 (asset_id='solana-devnet:sol' AND principal_lamports=5000 AND principal_token_atoms=0 AND usd_per_token='') OR
 (asset_id='solana-devnet:usdc' AND principal_lamports=0 AND principal_token_atoms=10310 AND usd_per_token='1.01' AND funding_cap_lamports=754475 AND funding_cap_usd=1.50)`
		if version == 103 {
			query = `SELECT COUNT(*) FROM merchant_sol_refund WHERE
 (principal_lamports=5000 AND principal_usdc_atoms=0 AND usd_per_usdc='') OR
 (principal_lamports=0 AND principal_usdc_atoms=10310 AND usd_per_usdc='1.01' AND funding_cap_lamports=754475 AND funding_cap_usd=1.50)`
		}
		var count int
		if err = db.QueryRow(query).Scan(&count); err != nil || count != 2 {
			t.Fatal("legacy refund changed", version, count, err)
		}
	}
	mustExec(t, db, `INSERT INTO merchant_sol_refund(order_id,previous_id,state,payment_signature,sender,recipient,asset_id,
 principal_lamports,principal_token_atoms,usd_per_token,fee_cap_lamports,usd_per_sol,principal_usd,fee_cap_usd,expires_at)
 VALUES(1,0,'quoted','signature','platform','payer',?,0,10205,'1.02',5000,'2000',0.01,0.01,UTC_TIMESTAMP(6)+INTERVAL 1 MINUTE)`, merchantTestUSDT)
	if err = m.Migrate(103); err == nil || !strings.Contains(err.Error(), "ck_sol_token_refund_rollback") {
		t.Fatal("unprotected test USDT refund downgrade", err)
	}
	var atoms int64
	if err = db.QueryRow("SELECT principal_token_atoms FROM merchant_sol_refund WHERE asset_id=?", merchantTestUSDT).Scan(&atoms); err != nil || atoms != 10205 {
		t.Fatal("lost test USDT refund", atoms, err)
	}
}
