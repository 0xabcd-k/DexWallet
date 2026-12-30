//go:build integration

package integration

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (f merchantSolFixture) combinedRefundService(t *testing.T, config bo.Config) *bo.Service {
	t.Helper()
	s, err := newMerchantFixtureService(sqlx.NewSqlConnFromDB(f.db), f.tx, f.users, f.client, f.ns, f.ledger, config)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func combinedRefundApplication(v bo.MerchantSolRefundPreview) bo.ApplySolRefund {
	return bo.ApplySolRefund{OrderNo: v.OrderNo, PaymentIdx: v.PaymentIdx, QuoteIdx: v.QuoteIdx, BalanceUSD: v.BalanceUSD,
		PrincipalSOL: v.PrincipalSOL, PrincipalUSD: v.PrincipalUSD, FeeCapSOL: v.NetworkFeeSOL, FeeCapUSD: v.FeeCapUSD, RefundUSDPerSOL: v.RefundUSDPerSOL, Reason: "returned book"}
}

func (f merchantSolFixture) checkSplitRefund(t *testing.T, payer, merchant, held string, completed int) {
	t.Helper()
	var ok bool
	err := f.db.QueryRow(`SELECT balance_usd=? AND refund_held_usd=? AND
 (SELECT balance=? AND held_balance=0 FROM user_account WHERE user_id=1 AND kind='usd_balance') AND
 (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_sol_refund')=? AND
 (SELECT COUNT(*) FROM event_outbox WHERE kind='merchant.sol_refunded' AND version=2 AND payload->>'$.balanceUsd'='0.01')=? AND
 (SELECT COUNT(*) FROM merchant_delivery WHERE sol_refund_id IS NOT NULL AND event_version=2 AND amount_usd=0.03)=?
 FROM merchant_payable WHERE merchant_id=1`, merchant, held, payer, completed, completed, completed).Scan(&ok)
	if err != nil || !ok {
		t.Fatal("split refund settlement", payer, merchant, held, completed, err)
	}
	if completed == 0 {
		return
	}
	entries, err := am.NewUserAccountModel(sqlx.NewSqlConnFromDB(f.db)).ListEntries(context.Background(), 1, am.StatementFilter{Kind: am.KindUSD}, 0, 1)
	if err != nil || len(entries) != 1 || entries[0].MerchantOrderToken != combinedTestToken || entries[0].BusinessType != "merchant_sol_refund" || entries[0].Amount.String() != "0.01" {
		t.Fatal("original payer statement", entries, err)
	}
}

func approveSplitRefund(t *testing.T, ctx context.Context, s *bo.Service, in bo.ApplySolRefund) {
	t.Helper()
	for range 2 {
		if _, err := s.ApplySolRefund(ctx, in); err != nil {
			t.Fatal("apply", err)
		}
	}
	row, err := s.ReviewSolRefund(ctx, bo.Actor{Realm: bo.Super}, bo.ReviewSolRefund{PaymentIdx: in.PaymentIdx, RefundIdx: in.QuoteIdx, ExpectedState: bo.RefundPending, Decision: bo.Approve, Reason: "verified both sources"})
	if err != nil || row.State != bo.SolRefundApproved || row.BalanceUsd.String() != "0.01" {
		t.Fatal("review", row.State, err)
	}
}

func TestMerchantCombinedSolRefund(t *testing.T) {
	withMerchantSolFixture(t, false, false, chainassets.SolanaDevnetSOL, "_mix_refund", func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
		f.checkCombined(t, ctx, "", false)
		ctx = merchantRefundContext(t, ctx, f)
		s := f.combinedRefundService(t, bo.Config{DevnetCombinedSOLRefunds: true})
		const principal = 11112
		original := merchantRefundRPCWithAmounts(t, f, 10000, principal, principal+10000, false)
		chain := refundPricing(t, original.endpoint, original.treasury, original.recipient, "3600")
		checkCombinedHistory(t, ctx, s, "combined", "0.01")
		order, err := s.FindOrder(ctx, "combined")
		if err != nil {
			t.Fatal(err)
		}
		if asset, e := s.MerchantSolanaRefundAsset(ctx, chain, order); e != nil || asset != chainassets.SolanaDevnetSOL {
			t.Fatal(asset, e)
		}
		preview := func() (bo.MerchantSolRefundPreview, error) { return s.PreviewMerchantSolRefund(ctx, chain, "combined") }
		v, err := preview()
		if err != nil || v.QuoteIdx != "" || v.ShortfallUSD != "0.05" || v.EstimatedDebitUSD != "0.08" || v.PrincipalUSD != "0.04" || v.BalanceUSD != "0.01" || v.PrincipalSOL != "0.000011112" || v.PaidSOL != "0.000021112" {
			t.Fatal("both shares and shortfall", v, err)
		}
		mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=0.08")
		mustExec(t, f.db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
		disabled, err := f.service.PreviewMerchantSolRefund(ctx, chain, "combined")
		if err != nil || disabled.ExecutionEnabled || disabled.QuoteIdx != "" || disabled.ShortfallUSD != "0.00" {
			t.Fatal("default quote only", disabled, err)
		}
		// A valid chain receipt and merchant voucher alone do not prove the payer spent this balance.
		mustExec(t, f.db, "UPDATE merchant_combined_sol_quote SET balance_usd=0.02")
		if _, err = preview(); err == nil {
			t.Fatal("accepted different balance share")
		}
		mustExec(t, f.db, "UPDATE merchant_combined_sol_quote SET balance_usd=0.01")
		mustExec(t, f.db, "UPDATE ledger_entry e JOIN account_hold h ON h.resolved_voucher_id=e.voucher_id SET e.amount=0.02 WHERE h.business_type='combined_sol_principal' AND e.side='debit'")
		if _, err = preview(); err == nil {
			t.Fatal("accepted different actual debit")
		}
		mustExec(t, f.db, "UPDATE ledger_entry e JOIN account_hold h ON h.resolved_voucher_id=e.voucher_id SET e.amount=0.01 WHERE h.business_type='combined_sol_principal' AND e.side='debit'")
		v, err = preview()
		if err != nil || v.QuoteIdx == "" || !v.ExecutionEnabled {
			t.Fatal(v, err)
		}
		in := combinedRefundApplication(v)
		if _, err = f.service.ApplySolRefund(ctx, in); err == nil {
			t.Fatal("disabled application")
		}
		for _, amount := range []string{"", "0.02"} {
			bad := in
			bad.BalanceUSD = amount
			if _, err = s.ApplySolRefund(ctx, bad); err == nil {
				t.Fatal("incorrect balance authorization")
			}
		}
		f.checkSplitRefund(t, "0.99", "0.08", "0", 0)
		approveSplitRefund(t, ctx, s, in)
		f.checkSplitRefund(t, "0.99", "0.08", "0.08", 0)
		payout, node := refundRPC(t, chainassets.DepositPreview{AssetID: f.asset, FeePayer: original.treasury, WalletAddress: original.source, Recipient: original.recipient})
		node.principal.Store(principal)
		node.fee.Store(5000)
		exec, idx := s.SolPayouts(), v.QuoteIdx
		r, err := exec.Sign(ctx, payout, idx, "", f.sponsor, 5000)
		if err != nil {
			t.Fatal(err)
		}
		sig := r.PayoutSignature
		if _, err = exec.Advance(ctx, payout, idx, sig, true); !errors.Is(err, chainreceipt.ErrUnconfirmed) {
			t.Fatal("unconfirmed", err)
		}
		node.failedSig.Store(sig)
		r, err = exec.Advance(ctx, payout, idx, sig, false)
		if err != nil || r.State != bo.SolRefundFeeReview {
			t.Fatal("failure", r.State, err)
		}
		f.checkSplitRefund(t, "0.99", "0.08", "0.08", 0)
		r, err = exec.Assess(ctx, idx, sig, bo.SolRefundDecision{Bearer: bo.SolFeePlatform, Operator: "test", Reason: "platform error"})
		if err != nil || r.MerchantLamports != 0 {
			t.Fatal("platform cost", err)
		}
		node.block.Store(refundBlock{refundHash(1100), 1100, 850})
		r, err = exec.Sign(ctx, payout, idx, sig, f.sponsor, 5000)
		if err != nil || r.PayoutSignature == sig {
			t.Fatal("retry", err)
		}
		sig = r.PayoutSignature
		if _, err = exec.Advance(ctx, payout, idx, sig, false); !errors.Is(err, chainsend.ErrOutcomeUnknown) {
			t.Fatal(err)
		}
		mustExec(t, f.db, "ALTER TABLE event_outbox ADD CONSTRAINT reject_split_refund CHECK(kind<>'merchant.sol_refunded')")
		if _, err = exec.Advance(ctx, payout, idx, sig, false); err == nil || !strings.Contains(err.Error(), "reject_split_refund") {
			t.Fatal("missing rollback", err)
		}
		f.checkSplitRefund(t, "0.99", "0.08", "0.08", 0)
		mustExec(t, f.db, "ALTER TABLE event_outbox DROP CHECK reject_split_refund")
		reopened, err := bo.NewDevnetSolPayouts(f.db, strings.Repeat("i", 32))
		if err != nil {
			t.Fatal(err)
		}
		before := node.submits.Load()
		for range 2 {
			r, err = reopened.Advance(ctx, payout, idx, sig, false)
			if err != nil || r.State != bo.RefundCompleted || r.MerchantLamports != 5000 || node.submits.Load() != before {
				t.Fatal("recovery", err, r.State)
			}
		}
		f.checkSplitRefund(t, "1.00", "0.02", "0", 1)
		checkRefundStatement(t, ctx, s, "0", 1)
		report, e := s.OwnMerchantStatement(ctx, bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}, bo.StatementFilter{Page: 1, Mode: bo.StatementPage, View: bo.StatementAll, OrderNo: "combined"})
		if e != nil || len(report.Items) != 3 || report.Items[0].Payable.StringFixed(2) != "-0.06" ||
			report.Items[0].Available().StringFixed(2) != "0.02" || report.Items[1].RefundHeld.StringFixed(2) != "0.08" || report.Items[2].Payable.StringFixed(2) != "0.03" {
			t.Fatal("split refund movements", report, e)
		}
	})
}

// Only the two pinned Devnet fixture wallets are accepted. This creates a new
// purchase and refunds its two original contributions in an isolated database.
func TestMerchantCombinedSolRefundDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_COMBINED_SOL_REFUND") != "purchase-and-refund-200000" {
		t.Skip("explicit Devnet round trip required")
	}
	withMerchantSolFixture(t, true, false, chainassets.SolanaDevnetSOL, "_mix_live", func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
		if err := testRun.Record("redis", "rate:"+f.ns+":chain_assets:query:merchant:1"); err != nil {
			t.Fatal(err)
		}
		f.checkCombined(t, ctx, "", false)
		ctx = merchantRefundContext(t, ctx, f)
		mustExec(t, f.db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
		s := f.combinedRefundService(t, bo.Config{DevnetCombinedSOLRefunds: true})
		v, err := s.PreviewMerchantSolRefund(ctx, f.chain, "combined")
		if err != nil || v.QuoteIdx == "" || v.BalanceUSD != "0.01" || v.PrincipalSOL != "0.0002" || v.PaidSOL != "0.00021" || v.EstimatedDebitUSD != "0.03" || v.NetworkFeeSOL != "0.000005" {
			t.Fatal("Devnet authorization", v, err)
		}
		f.finishSplitDevnetRefund(t, ctx, s, combinedRefundApplication(v))
	})
}

func TestMerchantCombinedUSDCRefundDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_COMBINED_USDC_REFUND") != "purchase-and-refund-20619" {
		t.Skip("explicit Devnet USDC round trip required")
	}
	if os.Getenv("DEXWALLET_TEST_MERCHANT_USDC_RECIPIENT") != "BS8ixAGFJDWJT5i92GSUw5zWt1x2TtENQG4HTQaHMkvr" {
		t.Fatal("dedicated existing merchant collector required")
	}
	checkCombinedTokenDevnetRefund(t, chainassets.SolanaDevnetUSDC)
}

func TestMerchantCombinedTestUSDTRefundDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_COMBINED_TEST_USDT_REFUND") != "purchase-and-refund-20409" {
		t.Skip("explicit Devnet test USDT round trip required")
	}
	if os.Getenv("DEXWALLET_TEST_MERCHANT_TEST_USDT_RECIPIENT") != "BS8ixAGFJDWJT5i92GSUw5zWt1x2TtENQG4HTQaHMkvr" {
		t.Fatal("dedicated existing merchant collector required")
	}
	checkCombinedTokenDevnetRefund(t, merchantTestUSDT)
}

func checkCombinedTokenDevnetRefund(t *testing.T, asset string) {
	t.Helper()
	merchantSolFixtureRounds(t, true, false, asset, "_split", 1, "1800", func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
		if err := testRun.Record("redis", "rate:"+f.ns+":chain_assets:query:merchant:1"); err != nil {
			t.Fatal(err)
		}
		f.checkCombined(t, ctx, "", false)
		ctx = merchantRefundContext(t, ctx, f)
		mustExec(t, f.db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
		config := bo.Config{DevnetCombinedUSDCRefunds: true}
		preview := (*bo.Service).PreviewMerchantUSDCRefund
		total, principal := "0.039175", "0.020619"
		if asset == merchantTestUSDT {
			config = bo.Config{DevnetCombinedTestUSDTRefunds: true}
			preview = (*bo.Service).PreviewMerchantTestUSDTRefund
			total, principal = "0.038776", "0.020409"
		}
		s := f.combinedRefundService(t, config)
		v, err := preview(s, ctx, f.chain, "combined")
		if err != nil || !v.ExecutionEnabled || v.QuoteIdx == "" || v.BalanceUSD != "0.01" || v.AssetID != f.asset || v.PaidToken != total ||
			v.PrincipalToken != principal || v.FundingSOL != "0" || v.EstimatedDebitUSD != "0.03" || v.NetworkFeeSOL != "0.000005" {
			t.Fatal("Devnet SPL authorization", v, err)
		}
		f.finishSplitDevnetRefund(t, ctx, s, applyTokenRefund(v))
	})
}

func (f merchantSolFixture) finishSplitDevnetRefund(t *testing.T, ctx context.Context, s *bo.Service, in bo.ApplySolRefund) {
	t.Helper()
	approveSplitRefund(t, ctx, s, in)
	f.checkSplitRefund(t, "0.99", "0.03", "0.03", 0)
	exec := s.SolPayouts()
	r, err := exec.Sign(ctx, f.chain, in.QuoteIdx, "", f.sponsor, 5000)
	if err != nil {
		t.Fatal(err)
	}
	sig := r.PayoutSignature
	t.Logf("original=%s refund=%s balance=%s lamports=%d token_atoms=%d", r.PaymentSignature, sig, in.BalanceUSD, r.PrincipalLamports, r.PrincipalTokenAtoms)
	for {
		r, err = exec.Advance(ctx, f.chain, in.QuoteIdx, sig, false)
		if err != nil && !errors.Is(err, chainreceipt.ErrUnconfirmed) && !errors.Is(err, chainsend.ErrOutcomeUnknown) {
			t.Fatal(err)
		}
		if r.State == bo.RefundCompleted {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(2 * time.Second):
		}
	}
	again, err := exec.Advance(ctx, f.chain, in.QuoteIdx, sig, true)
	if err != nil || again.VoucherId != r.VoucherId || r.MerchantLamports != 5000 || !r.ChargedFeeUsd.Decimal.IsZero() || !r.ChargedFundingUsd.IsZero() {
		t.Fatal("Devnet recovery", err)
	}
	f.checkSplitRefund(t, "1.00", "0.00", "0", 1)
	t.Logf("final=%s refund=%s fee=%d voucher=%d", r.State, sig, r.MerchantLamports, r.VoucherId.Int64)
}

func TestMerchantCombinedSolRefundMigration(t *testing.T) {
	checkCombinedRefundDowngrade(t, "split_refund_down", 109, "ck_sol_combined_refund_rollback")
}

func TestMerchantCombinedUSDCRefundMigration(t *testing.T) {
	checkCombinedRefundDowngrade(t, "split_usdc_down", 110, "ck_sol_refund_combined")
}

func TestMerchantCombinedTestUSDTRefundMigration(t *testing.T) {
	checkCombinedRefundDowngrade(t, "split_usdt_down", 111, "ck_sol_refund_combined_asset")
}

func checkCombinedRefundDowngrade(t *testing.T, label string, version uint, guard string) {
	t.Helper()
	name, dsn, db, err := testRun.NewDatabase(context.Background(), label)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(109); err != nil {
		t.Fatal(err)
	}
	seedBaseMerchant(t, db)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
 VALUES(1,'book','Shop','Book',10,15,'combined',?,'https://example.test','paid',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE)`, strings.Repeat("a", 32))
	mustExec(t, db, `INSERT INTO merchant_combined_sol_quote(quote_idx,order_id,payer_id,balance_usd,failure_cap_usd,snapshot_json,state,expires_at)
 VALUES(?,1,1,3,0,'{}','offered',UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE)`, strings.Repeat("b", 32))
	mustExec(t, db, `INSERT INTO merchant_sol_refund(order_id,combined_attempt_id,balance_usd,asset_id,previous_id,active_order_id,state,payment_signature,sender,recipient,
 principal_lamports,fee_cap_lamports,usd_per_sol,principal_usd,fee_cap_usd,expires_at,submitted_at,reason)
 VALUES(1,1,3,'solana-devnet:sol',0,1,'pending','signature','platform','payer',70000000,5000,'100',7,0,UTC_TIMESTAMP(6)+INTERVAL 1 MINUTE,UTC_TIMESTAMP(6),'requested')`)
	if version >= 110 {
		if err = m.Migrate(version); err != nil {
			t.Fatal(err)
		}
		asset := chainassets.SolanaDevnetUSDC
		if version == 111 {
			asset = merchantTestUSDT
		}
		mustExec(t, db, `UPDATE merchant_sol_refund SET asset_id=?,principal_lamports=0,principal_token_atoms=7000000,usd_per_token='1'`, asset)
	}
	if err = m.Migrate(version - 1); err == nil || !strings.Contains(err.Error(), guard) {
		t.Fatal("missing combined refund downgrade protection", err)
	}
	var intact bool
	if err = db.QueryRow("SELECT combined_attempt_id=1 AND balance_usd=3 AND principal_usd=7 FROM merchant_sol_refund").Scan(&intact); err != nil || !intact {
		t.Fatal("lost original split on downgrade", err)
	}
}
