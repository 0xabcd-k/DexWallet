//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type tonHoldQuoter struct{ withdrawalTestQuote }

func (tonHoldQuoter) PreviewTONWithdrawal(_ context.Context, _ int64, cfg chainassets.TONWithdrawalConfig, recipient, key string, _ decimal.Decimal) (chainassets.TONWithdrawalPreview, error) {
	return chainassets.TONWithdrawalPreview{Sender: cfg.Treasury, Recipient: recipient, RecipientState: "nonexist", PublicKey: key,
		Sent: decimal.New(1, -2), FeeBudget: decimal.New(1, -3), PlatformFee: decimal.New(387735, -9), USDPerTON: decimal.NewFromInt(10),
		RateVersion: "ton-hold", RateSource: "test_sheet", ExpiresAt: time.Now().Add(time.Minute)}, nil
}

func TestTONWithdrawalOrderFunds(t *testing.T) {
	ctx := context.Background()
	db, users := userDatabase(t, "ton_withdraw_hold")
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'ton payer')")
	conn, tx := sqlx.NewSqlConnFromDB(db), transaction.New(db)
	ledger := account.New(accounts.NewUserAccountModel(conn))
	api := "https://testnet.tonapi.io"
	cfg := &wd.Config{EnableTON: true, TONPreview: &chainassets.TONWithdrawalConfig{Treasury: "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212", TonAPIURL: api, FeeBudgetNano: 1000000}, MinUSD: "0.01", MaxUSD: "1.00", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
	if err := cfg.Check("local", "dev"); err != nil {
		t.Fatal(err)
	}
	var channel wd.Quoter = tonHoldQuoter{}
	if os.Getenv("DEXWALLET_TEST_TON_WITHDRAWAL_ORDER") == "1" {
		now := time.Now().Unix()
		live, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: api}},
			DepositQuotes: &chainassets.DepositQuoteConfig{Version: "ton-hold", AsOf: now - 1, ValidUntil: now + 300, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: "10", EstimatedGas: "0"}}}}, wdTestLimiter{})
		if err != nil {
			t.Fatal(err)
		}
		defer live.Close()
		channel = live
	}
	service := wd.New(conn, tx, users, ledger, channel, cfg)
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	addr, err := wallet.AddressFromPubKey(pub, wallet.ConfigV5R1Final{NetworkGlobalID: -3}, 0)
	if err != nil {
		t.Fatal(err)
	}
	a := user.Actor{UserID: 1, AuthVersion: 1}
	request := wd.QuoteRequest{AssetID: chainassets.TONTestnetNative, Recipient: addr.StringRaw(), PublicKey: hex.EncodeToString(pub), TotalUSD: "0.11"}
	q, err := service.QuoteOrder(ctx, a, request)
	if err != nil {
		t.Fatal(err)
	}
	q, err = service.Detail(ctx, 1, q.Id)
	if err != nil || q.Status != wd.Quoted || q.TonPublicKey != request.PublicKey || q.TonRecipientState != "nonexist" || !q.TonRecipientFeeNano.Valid || q.TonRecipientFeeNano.Int64 != 0 || !q.NetAtoms.Equal(decimal.NewFromInt(10000000)) || !q.FeeAtoms.Equal(decimal.NewFromInt(1000000)) || q.RateVersion != "ton-hold" || q.HoldId.Valid || q.FirstReceiptFeeAtoms.IsPositive() {
		t.Fatal(q, err)
	}
	credit := func(id, cents int64) {
		t.Helper()
		amount := decimal.New(cents, -2)
		err := tx.TransactCtx(ctx, func(ctx context.Context, s sqlx.Session) error {
			_, err := ledger.Post(ctx, s, account.Posting{Source: account.Source{Type: account.BusinessDeposit, ID: id, Action: account.ActionPost},
				Entries: []account.Entry{{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: amount}, account.Credit(1, accounts.KindUSD, amount)}})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	funds := func(available, held string) {
		t.Helper()
		var balance, frozen decimal.Decimal
		if err := db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&balance, &frozen); err != nil || balance.StringFixed(2) != available || frozen.StringFixed(2) != held {
			t.Fatal(balance, frozen, err)
		}
	}
	credit(1, 10)
	_, err = service.Confirm(ctx, a, q.Id, wd.TONNativeFeeRule)
	if !errors.Is(err, account.ErrInsufficientBalance) {
		t.Fatal("expected insufficient balance", err)
	}
	funds("0.10", "0.00")
	credit(2, 1)
	results := make(chan error, 2)
	for range 2 {
		go func() { _, e := service.Confirm(ctx, a, q.Id, wd.TONNativeFeeRule); results <- e }()
	}
	for range 2 {
		if e := <-results; e != nil {
			t.Fatal(e)
		}
	}
	funds("0.00", "0.11")
	held, err := service.Detail(ctx, 1, q.Id)
	if err != nil || held.Status != wd.Ready || !held.HoldId.Valid {
		t.Fatal(held, err)
	}
	cfg.EnableTON = false
	for range 2 {
		row, err := service.Cancel(ctx, a, q.Id)
		if err != nil || row.Status != wd.Cancelled {
			t.Fatal(row, err)
		}
	}
	funds("0.11", "0.00")
	var holds, sends int
	if err = db.QueryRow("SELECT (SELECT COUNT(*) FROM account_hold),(SELECT COUNT(*) FROM chain_send_intent)").Scan(&holds, &sends); err != nil || holds != 1 || sends != 0 {
		t.Fatal(holds, sends, err)
	}
	t.Logf("original quote: %s nanoton sent, recipient fee %d, estimated platform fee %s, budget %s; one $0.11 hold released", q.NetAtoms, q.TonRecipientFeeNano.Int64, q.EstimatedFeeAtoms.Decimal, q.FeeAtoms)
}

func TestTONWithdrawalQuoteMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "ton_hold_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, version := range []uint{58, 59, 58, 59} {
		if err := m.Migrate(version); err != nil {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'ton payer')")
	mustExec(t, db, "INSERT INTO usd_withdrawal(user_id,asset_id,sender,recipient,total_usd,usd_per_coin,net_atoms,fee_atoms,estimated_fee_atoms,ton_recipient_state,ton_recipient_fee_nano,rate_source,rate_version,expires_at,status,failure_fee_rule) VALUES(1,?,'platform','wallet',0.11,10,10000000,1000000,387735,'active',38907,'test_sheet','v1',UTC_TIMESTAMP(3),'quoted',?)", chainassets.TONTestnetNative, wd.TONNativeFeeRule)
	if err := m.Migrate(58); err == nil {
		t.Fatal("removed terms of an existing TON order")
	}
	var fee int64
	if err := db.QueryRow("SELECT ton_recipient_fee_nano FROM usd_withdrawal WHERE asset_id=?", chainassets.TONTestnetNative).Scan(&fee); err != nil || fee != 38907 {
		t.Fatal(fee, err)
	}
}
