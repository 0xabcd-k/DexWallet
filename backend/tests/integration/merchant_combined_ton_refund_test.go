//go:build integration

package integration

import (
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (f tonPaidFixture) checkCombinedTONCredit(t *testing.T, settled bool) {
	t.Helper()
	balance, count := "6.37", 0
	if settled {
		balance, count = "9.37", 1
	}
	var ok bool
	err := f.db.QueryRow(`SELECT balance=? AND held_balance=0 AND
        (SELECT COUNT(*) FROM event_outbox WHERE kind='merchant.ton_refunded' AND version=2 AND payload->>'$.balanceUsd'='3.00')=?
        FROM user_account WHERE user_id=1 AND kind='usd_balance'`, balance, count).Scan(&ok)
	if err != nil || !ok {
		t.Fatal("wrong payer balance or refund notice", balance, err)
	}
	if !settled {
		return
	}
	rows, err := am.NewUserAccountModel(sqlx.NewSqlConnFromDB(f.db)).ListEntries(f.ctx, 1, am.KindUSD, 0, 1)
	if err != nil || len(rows) != 1 || rows[0].MerchantOrderToken != strings.Repeat("b", 32) || rows[0].BusinessType != "merchant_ton_refund" || rows[0].Amount.String() != "3" {
		t.Fatal("missing combined TON statement", rows, err)
	}
}

func TestMerchantCombinedTONRefundSource(t *testing.T) {
	f := combinedTONOrder(t, "ton_combo_source")
	chain := tonRefundPreviewChain(t, f.q, "http://127.0.0.1:1")
	defer chain.Close()
	order, err := f.disabled.FindOrder(f.ctx, "book")
	if err != nil {
		t.Fatal(err)
	}
	if asset, e := f.disabled.MerchantTONRefundAsset(f.ctx, chain, order); e != nil || asset != chainassets.TONTestnetNative {
		t.Fatal("missing combined TON preview", asset, e)
	}
	const quote = tonRefundQuote(570000)
	preview := func() error {
		_, e := f.svc.PreviewMerchantTONRefund(f.ctx, quote, "book")
		return e
	}
	v, err := f.disabled.PreviewMerchantTONRefund(f.ctx, quote, "book")
	if err != nil || v.ExecutionEnabled || v.QuoteIdx != "" || v.BalanceUSD != "3.00" || v.PrincipalTON != "0.0076" || v.PaidTON != "0.008848675" || v.OriginalFeeTON != "0.001248661" || v.ChangeTON != "0.000000014" || v.EstimatedDebitUSD != "11.17" {
		t.Fatal("only the combined switch can authorize this refund", v, err)
	}
	mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=11.16")
	v, err = f.svc.PreviewMerchantTONRefund(f.ctx, quote, "book")
	if err != nil || v.QuoteIdx != "" || v.ShortfallUSD != "0.01" {
		t.Fatal("missing USD for combined refund", v, err)
	}
	mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=12.50")
	mustExec(t, f.db, "UPDATE merchant_ton_fee_quote SET combined_balance_usd=3.01")
	if preview() == nil {
		t.Fatal("changed balance amount")
	}
	mustExec(t, f.db, "UPDATE merchant_ton_fee_quote SET combined_balance_usd=3, principal_hold_id=change_hold_id")
	if preview() == nil {
		t.Fatal("accepted consumed change fee as principal")
	}
	mustExec(t, f.db, "UPDATE merchant_ton_fee_quote SET principal_hold_id=(SELECT id FROM account_hold WHERE business_type='combined_ton_principal')")
	v, err = f.svc.PreviewMerchantTONRefund(f.ctx, quote, "book")
	if err != nil || v.QuoteIdx == "" || !v.ExecutionEnabled || v.PrincipalUSD != "7.60" {
		t.Fatal("missing quote", v, err)
	}
	in := tonRefundApplication(v)
	if _, err = f.disabled.ApplyTONRefund(f.ctx, in); err == nil {
		t.Fatal("single TON switch accepted combined payment")
	}
	for _, amount := range []string{"", "0.00", "3.63"} {
		wrong := in
		wrong.BalanceUSD = amount
		if _, err = f.svc.ApplyTONRefund(f.ctx, wrong); err == nil {
			t.Fatal("accepted different USD principal", amount)
		}
	}
	f.approve(t, in)
	f.check(t, "12.50", "11.17", 0)
	f.checkCombinedTONCredit(t, false)
	cfg, err := testenv.AdminConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName = testRun.Name("database", "ton_combo_source")
	m, err := migration.Open(cfg.FormatDSN(), cfg.DBName, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(113); err == nil || !strings.Contains(err.Error(), "ck_ton_combined_refund_rollback") {
		t.Fatal("downgraded across combined TON refund", err)
	}
	f.check(t, "12.50", "11.17", 0)
}
