//go:build integration

package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/draw"
	"github.com/0xabcd-k/DexWallet/backend/logic/rewardtransfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	"github.com/0xabcd-k/DexWallet/backend/logic/task"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func checkMiniAppWallet(t *testing.T, s *shared.ServiceContext, api http.Handler, launch func(int64, int) string) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	const payer, receiver, channel = 51001, 51002, -51000
	mock, err := task.NewMock([]task.Fixture{{ChannelID: channel, TelegramUserID: payer, Status: task.MemberRegular}})
	if err != nil {
		t.Fatal(err)
	}
	conn := sqlx.NewSqlConnFromDB(s.DB)
	originalTasks, originalTransfers := s.Tasks, s.RewardTransfers
	defer func() { s.Tasks, s.RewardTransfers = originalTasks, originalTransfers }()
	s.Tasks = task.NewWithRewards(conn, mock, s.Tx, s.Accounts)
	cfg := risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}
	s.RewardTransfers = rewardtransfer.New(conn, s.Tx, s.Accounts, cfg.Assessor())
	for _, title := range []string{"Mini welcome", "Mini progress"} {
		_, err = s.DB.ExecContext(ctx, `INSERT INTO task_definition(kind,status,verification_mode,title,description,base_points,channel_id,starts_at,ends_at)
            VALUES('telegram_channel_follow','active','mock',?,'Local channel',?,?,UTC_TIMESTAMP()-INTERVAL 1 HOUR,UTC_TIMESTAMP()+INTERVAL 1 HOUR)`,
			title, task.ProThreshold-task.FirstProgress, channel)
		if err != nil {
			t.Fatal(err)
		}
	}
	// Isolated rule version: one real draw always pays $1, reaching the $2 minimum
	// together with the first-task award. Never seed a balance or change the sample table.
	rules := draw.SampleRules()
	for i, prize := range rules.Prizes {
		rules.Prizes[i].Weight = 0
		if prize.Code == draw.PrizeLarge {
			rules.Prizes[i].Weight = draw.TotalWeight
			rules.RTP = prize.RewardUSD.Div(decimal.New(draw.PriceCents, -2))
		}
	}
	if _, err = s.Draws.Publish(ctx, "miniapp_fixed_test", rules); err != nil {
		t.Fatal(err)
	}

	// Both users are created by the browser's signed Telegram login. Journal
	// their cache entries even when the test fails partway through a login.
	recordUser := func(telegram int64) int64 {
		var id int64
		err := s.DB.QueryRowContext(t.Context(), "SELECT user_id FROM telegram_identity WHERE telegram_user_id=?", telegram).Scan(&id)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) || !t.Failed() {
				t.Error(err)
			}
			return 0
		}
		if err := testRun.Record("redis", s.RedisKey("user", strconv.FormatInt(id, 10))); err != nil {
			t.Error(err)
		}
		return id
	}
	defer func() {
		payerID, receiverID := recordUser(payer), recordUser(receiver)
		if !t.Failed() {
			checkMiniAppLedger(t, s, payerID, receiverID)
		}
	}()
	runUserBrowser(t, ctx, api, "miniapp-wallet.mjs", map[string]string{
		"payer": launch(payer, 1), "receiver": launch(receiver, 2),
		"reopen": launch(payer, 3), "profile": t.TempDir(),
	})
}

func checkMiniAppLedger(t *testing.T, s *shared.ServiceContext, payer, receiver int64) {
	t.Helper()
	for id, want := range map[int64]map[string]string{
		payer:    {accounts.KindUSD: "0.75", accounts.KindRewardUSD: "0.00", accounts.KindTaskPoints: "900"},
		receiver: {accounts.KindUSD: "1.25", accounts.KindRewardUSD: "0.00", accounts.KindTaskPoints: "0"},
	} {
		balances, err := s.Accounts.List(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range balances {
			if b.Balance != want[b.Kind] || b.TotalBalance != b.Balance {
				t.Errorf("user %d: got %+v, want %s available and nothing held", id, b, want[b.Kind])
			}
			delete(want, b.Kind)
		}
		if len(want) != 0 {
			t.Errorf("user %d missing accounts: %v", id, want)
		}
	}
	var orders, vouchers, lines, debits, credits int
	err := s.DB.QueryRowContext(t.Context(), `SELECT COUNT(DISTINCT r.id), COUNT(DISTINCT v.id), COUNT(e.id),
        COUNT(CASE WHEN a.kind=? AND e.side=? AND e.balance_after=0 THEN 1 END),
        COUNT(CASE WHEN a.kind=? AND e.side=? AND e.balance_after=2 THEN 1 END)
        FROM reward_transfer r
        LEFT JOIN ledger_voucher v ON v.id=r.submission_voucher_id AND v.business_type=? AND v.business_id=r.id AND v.action=?
            AND r.status=? AND r.amount=2
        LEFT JOIN ledger_entry e ON e.voucher_id=v.id
        LEFT JOIN user_account a ON a.id=e.account_id AND a.user_id=r.user_id AND e.unit=? AND e.amount=r.amount AND e.balance_part=?
        WHERE r.user_id=?`,
		accounts.KindRewardUSD, account.SideDebit, accounts.KindUSD, account.SideCredit,
		account.BusinessRewardTransfer, rewardtransfer.ActionSubmit, rewardtransfer.Completed,
		accounts.UnitUSD, accounts.BalanceAvailable, payer).Scan(&orders, &vouchers, &lines, &debits, &credits)
	if err != nil {
		t.Fatal(err)
	}
	if orders != 1 || vouchers != 1 || lines != 2 || debits != 1 || credits != 1 {
		t.Fatalf("reward transfers=%d vouchers=%d entries=%d reward debits=%d USD credits=%d", orders, vouchers, lines, debits, credits)
	}

	err = s.DB.QueryRowContext(t.Context(), `SELECT COUNT(DISTINCT o.id), COUNT(DISTINCT v.id), COUNT(e.id),
        COUNT(CASE WHEN a.user_id=o.sender_id AND e.side=? AND e.amount=1.25 AND e.balance_after=0.75 THEN 1 END),
        COUNT(CASE WHEN a.user_id=o.recipient_id AND e.side=? AND e.amount=1.25 AND e.balance_after=1.25 THEN 1 END)
        FROM transfer_order o
        LEFT JOIN ledger_voucher v ON v.id=o.voucher_id AND v.business_type=? AND v.business_id=o.id AND v.action=?
            AND o.recipient_id=? AND o.amount=1.25
        LEFT JOIN ledger_entry e ON e.voucher_id=v.id
        LEFT JOIN user_account a ON a.id=e.account_id AND a.kind=? AND e.unit=? AND e.balance_part=?
        WHERE o.sender_id=?`,
		account.SideDebit, account.SideCredit, account.BusinessTransfer, account.ActionPost, receiver,
		accounts.KindUSD, accounts.UnitUSD, accounts.BalanceAvailable, payer).Scan(&orders, &vouchers, &lines, &debits, &credits)
	if err != nil {
		t.Fatal(err)
	}
	if orders != 1 || vouchers != 1 || lines != 2 || debits != 1 || credits != 1 {
		t.Fatalf("orders=%d vouchers=%d entries=%d payer debits=%d recipient credits=%d", orders, vouchers, lines, debits, credits)
	}
	t.Log("One reward transfer and one payment, each with a balanced voucher. Payer $0.75, receiver $1.25, no holds.")
}
