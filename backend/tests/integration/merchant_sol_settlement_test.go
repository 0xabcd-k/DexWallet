//go:build integration

package integration

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	transfers "github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	settlementTreasury = "DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN"
	settlementWallet   = "9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf"
)

type settlementRates struct{}

func (settlementRates) PreviewTONUSDTSettlement(context.Context, int64, chainassets.TONWithdrawalConfig, string, string, decimal.Decimal) (chainassets.TONUSDTWithdrawalPreview, error) {
	panic("unexpected TON USDT quote")
}

func (settlementRates) PreviewTONWithdrawal(context.Context, int64, chainassets.TONWithdrawalConfig, string, string, decimal.Decimal) (chainassets.TONWithdrawalPreview, error) {
	panic("unexpected TON quote")
}

func (settlementRates) QuoteNileUSDTWithdrawal(context.Context, int64, string, string, decimal.Decimal, int64) (chainassets.WithdrawalTerms, error) {
	return chainassets.WithdrawalTerms{}, errors.New("unexpected Nile test USDT quote for SOL")
}

func (settlementRates) QuoteWithdrawal(_ context.Context, merchant int64, asset, sender, to string, total decimal.Decimal) (chainassets.WithdrawalTerms, error) {
	if asset != chainassets.SolanaDevnetSOL || merchant != -1 || sender != settlementTreasury || to != settlementWallet {
		return chainassets.WithdrawalTerms{}, errors.New("wrong merchant, treasury or approved wallet")
	}
	rate, fee := decimal.NewFromInt(100), decimal.NewFromInt(5000)
	return chainassets.WithdrawalTerms{Rate: rate, GasRate: rate, RateVersion: "v1", RateSource: "fixture", FeeAtoms: fee,
		NetAtoms: total.Shift(7).Sub(fee), ExpiresAt: time.Now().UTC().Add(time.Minute).Truncate(time.Millisecond)}, nil
}

func settlementFixture(t *testing.T, name string, review bool) (context.Context, *sql.DB, *ledgerFixture, *bo.Service, *bo.Service) {
	t.Helper()
	return settlementTreasuryFixture(t, name, review, settlementTreasury, chainassets.SolanaDevnetSOL)
}

func settlementTreasuryFixture(t *testing.T, name string, review bool, treasury, asset string) (context.Context, *sql.DB, *ledgerFixture, *bo.Service, *bo.Service) {
	t.Helper()
	db, users := userDatabase(t, name)
	seedBaseMerchant(t, db)
	client := redis.NewClient(&redis.Options{Addr: testenv.RedisAddress, Password: os.Getenv("DEXWALLET_REDIS_PASSWORD")})
	t.Cleanup(func() { client.Close() })
	ns := testRun.Name("redis", name)
	ctx := merchantRefundContext(t, context.Background(), merchantSolFixture{db: db, ns: ns})
	conn, tx := sqlx.NewSqlConnFromDB(db), transaction.New(db)
	ledger := &ledgerFixture{db, account.New(am.NewUserAccountModel(conn)), tx}
	svc := func(enabled bool, token string) *bo.Service {
		cfg := bo.Config{
			DevnetSettlementTreasury: treasury, DevnetSOLSettlements: enabled, DevnetSOLSettlementReview: review,
			DevnetUSDCSettlements: token == chainassets.SolanaDevnetUSDC, DevnetTestUSDTSettlements: token == merchantTestUSDT,
		}
		cfg.SetDevnetTestUSDTAssets(token, merchantTestUSDT)
		if chainassets.IsTONWithdrawalAsset(asset) {
			cfg = bo.Config{TONSettlementPreview: &chainassets.TONWithdrawalConfig{Treasury: treasury, TonAPIURL: "https://testnet.tonapi.io", FeeBudgetNano: 1000000, JettonFeeBudgetNano: 5000000}, TONSettlements: enabled && asset == chainassets.TONTestnetNative, TONUSDTSettlements: enabled && asset == chainassets.TONDepositTestUSDT}
		} else if asset == chainassets.NileWithdrawalUSDT {
			cfg = bo.Config{NileSettlementTreasury: treasury, NileTRXSettlements: !enabled, NileUSDTSettlements: enabled, NileSettlementUSDTEnergyLimitSun: 3000000, NileTreasuryUSDTEnergyLimitSun: 3000000}
		} else if asset == chainassets.TRONNileTRX {
			cfg = bo.Config{NileSettlementTreasury: treasury, NileTRXSettlements: enabled}
		} else if chainassets.IsBaseWithdrawalAsset(asset) {
			eth := asset == chainassets.BaseSepoliaETH
			cfg = bo.Config{BaseSepoliaSettlementTreasury: treasury, BaseSepoliaETHSettlements: enabled == eth, BaseSepoliaUSDCSettlements: enabled != eth,
				BaseSepoliaETHUnappliedRefunds: enabled == eth, BaseSepoliaUSDCUnappliedRefunds: enabled != eth}
		}
		cfg.TONTestnetShortfalls = enabled && asset == chainassets.TONTestnetNative
		cfg.TONTestnetUSDTShortfalls = enabled && asset == chainassets.TONDepositTestUSDT
		cfg.BaseSepoliaETHShortfalls = enabled && asset == chainassets.BaseSepoliaETH
		cfg.BaseSepoliaUSDCShortfalls = enabled && chainassets.IsBaseWithdrawalAsset(asset) && asset != chainassets.BaseSepoliaETH
		cfg.DevnetSOLShortfalls = enabled
		cfg.DevnetUSDCShortfalls = token == chainassets.SolanaDevnetUSDC
		cfg.DevnetTestUSDTShortfalls = token == merchantTestUSDT
		if enabled {
			cfg.UnderpaymentRefundAssets = []string{token}
		}
		cfg.DevnetSOLUnappliedRefunds = enabled
		cfg.DevnetUSDCUnappliedRefunds = enabled && token == chainassets.SolanaDevnetUSDC
		cfg.DevnetTestUSDTUnappliedRefunds = enabled && token == merchantTestUSDT
		cfg.TONTestnetUSDTSurplus = enabled
		if chainassets.IsTONWithdrawalAsset(asset) {
			cfg.TONTestnetTONUnappliedRefunds = enabled == (asset == chainassets.TONTestnetNative)
			cfg.TONTestnetUSDTUnappliedRefunds = !cfg.TONTestnetTONUnappliedRefunds
		}
		s, e := newMerchantFixtureService(conn, tx, users, client, ns, ledger.accounts, cfg)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	// Enable the other token in preview to exercise the independent switches.
	other := ""
	if asset == merchantTestUSDT {
		other = chainassets.SolanaDevnetUSDC
	} else if asset == chainassets.SolanaDevnetUSDC {
		other = merchantTestUSDT
	}
	return ctx, db, ledger, svc(true, asset), svc(other != "", other)
}

func TestMerchantSolSettlementApplication(t *testing.T) {
	ctx, db, ledger, s, preview := settlementFixture(t, "sol_settle", false)
	merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
	admin := bo.Actor{Realm: bo.Super}
	idx := func(kind bo.Realm, id int64) string {
		t.Helper()
		v, e := s.Idx(kind, id)
		if e != nil || v == "" {
			t.Fatal(kind, id, e)
		}
		return v
	}
	funds := func(income, payable, refund, held, available string) bo.MerchantFunds {
		t.Helper()
		f, e := s.OwnMerchantFunds(ctx, merchant)
		if e != nil || f.Income.StringFixed(2) != income || f.Payable.StringFixed(2) != payable || f.RefundHeld.StringFixed(2) != refund || f.SettlementHeld.StringFixed(2) != held || f.Available.StringFixed(2) != available {
			t.Fatal("funds", f, e)
		}
		return f
	}
	if funds("0.00", "0.00", "0.00", "0.00", "0.00").CanQuote {
		t.Fatal("no approved destination")
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	if _, err := ledger.post(funding(1, 1, "15.00")); err != nil {
		t.Fatal(err)
	}
	const amount = "12.50"
	order, err := s.CreateOrder(ctx, bo.OrderInput{OrderNo: "book", Title: "Book", AmountUSD: amount, ValidMinutes: 15, Methods: []string{bo.OrderBalance}}, transfers.Config{WebURL: "https://shop.example/"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.PayBalance(ctx, user.Actor{UserID: 1, AuthVersion: 1}, order.ShareToken, idx(bo.OrderRealm, order.Id), amount); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO merchant_settlement_address(merchant_id,version,network,asset_id,address,state)
 VALUES(1,1,?,?,?,'approved'),(1,2,?,?,?,'pending')`, chainassets.SolanaDevnet, chainassets.SolanaDevnetSOL, settlementWallet, chainassets.SolanaDevnet, chainassets.SolanaDevnetSOL, "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5")
	f := funds(amount, amount, "0.00", "0.00", amount)
	if !f.CanApply || f.Address.Version != 1 {
		t.Fatal("pending version replaced approved one", f)
	}
	for _, bad := range []string{"-10", "9.99", "10.001", "12.51"} {
		if _, err = s.QuoteSolSettlement(ctx, merchant, settlementRates{}, 1, bad); err == nil {
			t.Fatal("invalid USD accepted", bad)
		}
	}
	q, err := preview.QuoteSolSettlement(ctx, merchant, settlementRates{}, 1, "10")
	if err != nil || q.Id != 0 || q.NetLamports != 99995000 || q.FeeCapLamports != 5000 {
		t.Fatal("preview", q, err)
	}
	quote := func() string {
		t.Helper()
		q, e := s.QuoteSolSettlement(ctx, merchant, settlementRates{}, 1, "10")
		if e != nil {
			t.Fatal(e)
		}
		return idx(bo.SolSettlementRealm, q.Id)
	}
	expired := quote()
	mustExec(t, db, "UPDATE merchant_sol_settlement SET expires_at=UTC_TIMESTAMP(3) WHERE state='quoted'")
	if _, err = s.ApplySolSettlement(ctx, merchant, expired, bo.SettlementConsent{}); err == nil {
		t.Fatal("expired terms accepted")
	}
	first, second, stale := quote(), quote(), quote()
	if _, err = preview.ApplySolSettlement(ctx, merchant, first, bo.SettlementConsent{}); err == nil {
		t.Fatal("disabled applications accepted")
	}
	mustExec(t, db, "INSERT INTO merchant_user(email,password_hash,must_change_password) VALUES('other@example.test','unused',0)")
	mustExec(t, db, "INSERT INTO merchant_enterprise(main_account_id) VALUES(2)")
	mustExec(t, db, "INSERT INTO merchant_profile(enterprise_id,state,revision,details_json) VALUES(2,'active',1,'{}')")
	other := bo.Actor{Realm: bo.Merchant, ID: 2, Version: 1}
	if _, err = s.ApplySolSettlement(ctx, other, first, bo.SettlementConsent{}); err == nil {
		t.Fatal("another merchant spent the quote")
	}
	funds(amount, amount, "0.00", "0.00", amount)
	// An audit write failure must roll back both state and the hold, leaving
	// the same quote usable. A paused merchant can still read its own funds.
	mustExec(t, db, "UPDATE merchant_profile SET state='paused' WHERE id=1")
	if funds(amount, amount, "0.00", "0.00", amount).CanApply {
		t.Fatal("paused merchant could apply")
	}
	if data, e := s.OwnMerchantStatement(ctx, merchant, bo.StatementFilter{Page: 1, Mode: bo.StatementPage, View: bo.StatementAll}); e != nil || len(data.Items) != 1 || data.Items[0].Kind != bo.StatementPayment {
		t.Fatal("paused merchant history should only show payment", data, e)
	}
	if _, err = s.ApplySolSettlement(ctx, merchant, first, bo.SettlementConsent{}); err == nil {
		t.Fatal("paused merchant submitted a prior quote")
	}
	mustExec(t, db, "UPDATE merchant_profile SET state='active' WHERE id=1")
	mustExec(t, db, "ALTER TABLE backoffice_audit ADD CONSTRAINT test_apply_rollback CHECK (action<>'apply_sol_settlement' OR result<>'success')")
	if _, err = s.ApplySolSettlement(ctx, merchant, first, bo.SettlementConsent{}); err == nil {
		t.Fatal("unaudited reservation")
	}
	mustExec(t, db, "ALTER TABLE backoffice_audit DROP CHECK test_apply_rollback")
	funds(amount, amount, "0.00", "0.00", amount)
	// Competing submissions combined exceed the shared payable.
	type result struct {
		idx string
		err error
	}
	done := make(chan result, 2)
	for _, id := range []string{first, second} {
		go func() { _, e := s.ApplySolSettlement(ctx, merchant, id, bo.SettlementConsent{}); done <- result{id, e} }()
	}
	winner, loser := <-done, <-done
	if winner.err != nil {
		winner, loser = loser, winner
	}
	var problem *apperror.Error
	if winner.err != nil || !errors.As(loser.err, &problem) || problem.Code != apperror.InsufficientBalance {
		t.Fatal("competing holds", winner, loser)
	}
	if rows, e := s.OwnSolSettlements(ctx, other, 1, winner.idx); e != nil || len(rows) != 0 {
		t.Fatal("another merchant saw settlement", e)
	}
	for _, filter := range []bo.StatementFilter{
		{View: bo.StatementAll, Page: 1, Mode: bo.StatementPage},
		{View: bo.StatementSettlement, Page: 1, Mode: bo.StatementExport, SettlementIdx: winner.idx},
	} {
		if data, e := s.OwnMerchantStatement(ctx, other, filter); e != nil || len(data.Items) != 0 {
			t.Fatal("another merchant saw movements", e)
		}
	}
	if _, err = s.RejectSolSettlement(ctx, merchant, winner.idx, bo.SettlementReview{Reason: "wrong role"}); err == nil {
		t.Fatal("merchant rejected application")
	}
	refund := bo.ApplyRefund{OrderNo: order.OrderNo, PaymentIdx: idx(bo.PaymentRealm, order.Id), Attempt: 1, AmountUSD: amount, Reason: "return"}
	if _, err = s.ApplyBalanceRefund(ctx, refund); err != nil {
		t.Fatal(err)
	}
	held, err := s.LatestBalanceRefund(ctx, order.Id)
	if err != nil || held.State != bo.RefundAwaitingFunds {
		t.Fatal("refund spent settlement hold", held, err)
	}
	funds(amount, amount, "0.00", "10.00", "2.50")
	pending, err := s.PendingSolSettlements(ctx, admin, bo.QueuePage{Page: 1})
	if err != nil || len(pending) != 1 || pending[0].Recipient != settlementWallet {
		t.Fatal("review queue", pending, err)
	}
	mustExec(t, db, "ALTER TABLE backoffice_audit ADD CONSTRAINT test_reject_rollback CHECK (action<>'reject_sol_settlement' OR result<>'success')")
	if _, err = preview.RejectSolSettlement(ctx, admin, winner.idx, bo.SettlementReview{Reason: "needs new quote"}); err == nil {
		t.Fatal("unaudited release")
	}
	mustExec(t, db, "ALTER TABLE backoffice_audit DROP CHECK test_reject_rollback")
	funds(amount, amount, "0.00", "10.00", "2.50")
	if _, err = preview.RejectSolSettlement(ctx, admin, winner.idx, bo.SettlementReview{Reason: "needs new quote"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplyBalanceRefund(ctx, refund); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplySolSettlement(ctx, merchant, loser.idx, bo.SettlementConsent{}); !errors.As(err, &problem) || problem.Code != apperror.InsufficientBalance {
		t.Fatal("settlement used refund hold", err)
	}
	funds(amount, amount, amount, "0.00", "0.00")
	if _, err = s.ReviewBalanceRefund(ctx, admin, bo.ReviewRefund{RefundIdx: idx(bo.RefundRealm, held.Id), PaymentIdx: refund.PaymentIdx, AmountUSD: amount, Decision: bo.RejectRefund, Reason: "cancel refund"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplySolSettlement(ctx, merchant, loser.idx, bo.SettlementConsent{}); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "UPDATE merchant_settlement_address SET state='approved' WHERE merchant_id=1 AND version=2")
	if _, err = s.ApplySolSettlement(ctx, merchant, stale, bo.SettlementConsent{}); !errors.As(err, &problem) || problem.Code != apperror.Conflict {
		t.Fatal("stale wallet", err)
	}
	if _, err = preview.RejectSolSettlement(ctx, admin, winner.idx, bo.SettlementReview{Reason: "needs new quote"}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{winner.idx: bo.SettlementRejected, loser.idx: bo.SettlementPending} {
		got, e := preview.ApplySolSettlement(ctx, merchant, id, bo.SettlementConsent{})
		if e != nil || got.Recipient != settlementWallet || got.State != want {
			t.Fatal("replayed submission", got, e)
		}
	}
	if funds(amount, amount, "0.00", "10.00", "2.50").Address.Version != 2 {
		t.Fatal("current address not updated")
	}
	history, err := s.OwnSolSettlements(ctx, merchant, 1, "")
	if err != nil || len(history) != 2 {
		t.Fatal("history includes unsubmitted quotes", history, err)
	}
	if _, err = db.Exec("UPDATE merchant_payable SET refund_held_usd=2.51 WHERE merchant_id=1"); err == nil {
		t.Fatal("overcommit accepted")
	}
}
