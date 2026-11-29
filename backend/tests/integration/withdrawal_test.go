//go:build integration

package integration

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
	"os"
	"testing"
	"time"
)

const wdTreasury = "DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN"
const wdRecipient = "9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf"

type withdrawalTestQuote struct{}

func (withdrawalTestQuote) QuoteWithdrawal(context.Context, int64, string, string, string, decimal.Decimal) (chainassets.WithdrawalTerms, error) {
	return chainassets.WithdrawalTerms{Rate: decimal.NewFromInt(100), NetAtoms: decimal.NewFromInt(49995000), FeeAtoms: decimal.NewFromInt(5000), RateSource: "test_sheet", RateVersion: "withdraw_test", ExpiresAt: time.Now().UTC().Add(time.Minute)}, nil
}

type wdTestLimiter struct{}

func (wdTestLimiter) Allow(context.Context, int64) error { return nil }
func TestWithdrawalLiveDevnetQuote(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_SOL_WITHDRAWAL_QUOTE") != "1" {
		t.Skip("read-only Devnet quote")
	}
	now := time.Now().Unix()
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: "https://api.devnet.solana.com"}}, DepositQuotes: &chainassets.DepositQuoteConfig{Version: "withdrawal-readonly", AsOf: now - 60, ValidUntil: now + 180, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.SolanaDevnetSOL, USDPerCoin: "100", EstimatedGas: "0.000005"}}}}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	q, err := chain.QuoteSolWithdrawal(context.Background(), 1, wdTreasury, wdRecipient, decimal.NewFromInt(5))
	if err != nil {
		t.Fatal(err)
	}
	if !q.NetAtoms.Add(q.FeeAtoms).Equal(decimal.NewFromInt(50000000)) || !q.ExpiresAt.After(time.Now()) {
		t.Fatal("incorrect quote", q)
	}
	t.Logf("Devnet read-only: treasury=%s destination=%s USD=5 rate=%s fee_lamports=%s net_lamports=%s as_of=%s", wdTreasury, wdRecipient, q.Rate, q.FeeAtoms, q.NetAtoms, time.Now().UTC().Format(time.RFC3339))
}
func TestWithdrawalApplicationAndReview(t *testing.T) {
	ctx := context.Background()
	db, users := userDatabase(t, "usd_withdraw")
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer'),(2,'other')")
	mustExec(t, db, "INSERT INTO admin_user(id,email,password_hash) VALUES(1,'review@example.test','unused')")
	conn := sqlx.NewSqlConnFromDB(db)
	tx := transaction.New(db)
	ledger := account.New(accounts.NewUserAccountModel(conn))
	err := tx.TransactCtx(ctx, func(ctx context.Context, s sqlx.Session) error {
		_, e := ledger.Post(ctx, s, account.Posting{Source: account.Source{Type: account.BusinessDeposit, ID: 990609, Action: account.ActionPost}, Entries: []account.Entry{{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: decimal.NewFromInt(5)}, account.Credit(1, accounts.KindUSD, decimal.NewFromInt(5))}})
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &wd.Config{Treasury: wdTreasury, MinUSD: "5", MaxUSD: "25", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Review}}
	service := wd.New(conn, tx, users, ledger, withdrawalTestQuote{}, cfg)
	a := user.Actor{UserID: 1, AuthVersion: 1}
	b := user.Actor{UserID: 2, AuthVersion: 1}
	offer := func() int64 {
		r, e := service.Quote(ctx, a, wdRecipient, "5")
		if e != nil {
			t.Fatal(e)
		}
		return r.Id
	}
	funds := func(available, held string) {
		t.Helper()
		var row struct {
			Available decimal.Decimal `db:"balance"`
			Held      decimal.Decimal `db:"held_balance"`
		}
		e := conn.QueryRowCtx(ctx, &row, "SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'")
		if e != nil || row.Available.String() != available || row.Held.String() != held {
			t.Fatal("funds", row, e)
		}
	}
	review := func(id int64, decision string) (string, error) {
		var status string
		e := tx.TransactCtx(ctx, func(ctx context.Context, s sqlx.Session) error {
			r, _, e := service.ReviewInSession(ctx, s, id, 1, decision, "test review")
			if r != nil {
				status = r.Status
			}
			return e
		})
		return status, e
	}
	if _, e := service.Quote(ctx, a, wdRecipient, "4.99"); e == nil {
		t.Fatal("under minimum")
	}
	id := offer()
	funds("5", "0")
	if _, e := service.Confirm(ctx, b, id, wd.FailedFeeRule); e == nil {
		t.Fatal("foreign confirmation")
	}
	mustExec(t, db, "UPDATE user SET payment_restricted_until=DATE_ADD(UTC_TIMESTAMP(),INTERVAL 1 DAY) WHERE id=1")
	if _, e := service.Confirm(ctx, a, id, wd.FailedFeeRule); e == nil {
		t.Fatal("rebind restriction")
	}
	funds("5", "0")
	mustExec(t, db, "UPDATE user SET payment_restricted_until=NULL WHERE id=1")
	results := make(chan error, 2)
	for range 2 {
		go func() { _, e := service.Confirm(ctx, a, id, wd.FailedFeeRule); results <- e }()
	}
	for range 2 {
		if e := <-results; e != nil {
			t.Fatal(e)
		}
	}
	funds("0", "5")
	if _, e := service.Confirm(ctx, a, offer(), wd.FailedFeeRule); e == nil {
		t.Fatal("overspent held balance")
	}
	r, e := service.Detail(ctx, a.UserID, id)
	if e != nil || r.Status != wd.PendingReview || !r.HoldId.Valid {
		t.Fatal(r, e)
	}
	for range 2 {
		if status, e := review(id, wd.Reject); e != nil || status != wd.Rejected {
			t.Fatal(status, e)
		}
	}
	funds("5", "0")
	if _, e = review(id, wd.Approve); e == nil {
		t.Fatal("conflicting review")
	}
	id = offer()
	if _, e = service.Confirm(ctx, a, id, wd.FailedFeeRule); e != nil {
		t.Fatal(e)
	}
	mustExec(t, db, "UPDATE usd_withdrawal SET expires_at=UTC_TIMESTAMP(3) WHERE id=?", id)
	// A slow manual review preserves the user's accepted terms and original hold.
	if status, e := review(id, wd.Approve); e != nil || status != wd.Ready {
		t.Fatal(status, e)
	}
	funds("0", "5")
	for range 2 {
		if _, e = service.Cancel(ctx, a, id); e != nil {
			t.Fatal(e)
		}
	}
	funds("5", "0")
	id = offer()
	mustExec(t, db, "UPDATE usd_withdrawal SET expires_at=UTC_TIMESTAMP(3) WHERE id=?", id)
	if _, e = service.Confirm(ctx, a, id, wd.FailedFeeRule); e == nil {
		t.Fatal("expired quote accepted")
	}
	funds("5", "0")
	cfg.Risk.DefaultDecision = risk.Allow
	service = wd.New(conn, tx, users, ledger, withdrawalTestQuote{}, cfg)
	id = offer()
	r, e = service.Confirm(ctx, a, id, wd.FailedFeeRule)
	if e != nil || r.Status != wd.Ready {
		t.Fatal("risk allow", e)
	}
	funds("0", "5")
	if _, e = service.Cancel(ctx, b, id); e == nil {
		t.Fatal("foreign cancellation")
	}
	var count int
	if e = db.QueryRow("SELECT COUNT(*) FROM account_hold WHERE business_type='withdrawal' AND business_id=?", id).Scan(&count); e != nil || count != 1 {
		t.Fatal("hold count", count, e)
	}
}
