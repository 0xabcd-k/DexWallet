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
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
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

type jettonOrderQuote struct{ withdrawalTestQuote }

func (jettonOrderQuote) PreviewTONUSDTWithdrawal(_ context.Context, _ int64, cfg chainassets.TONWithdrawalConfig, recipient, key string, total decimal.Decimal) (chainassets.TONUSDTWithdrawalPreview, error) {
	return chainassets.TONUSDTWithdrawalPreview{Sender: cfg.Treasury, Recipient: recipient, PublicKey: key, RecipientState: "active",
		NetUSDT: total.Sub(decimal.New(5, -2)), Budget: decimal.New(5, -3), NetworkFee: decimal.New(277, -5), AccountFunding: decimal.New(2352, -9),
		USDPerTON: decimal.NewFromInt(10), USDPerUSDT: decimal.NewFromInt(1), RateVersion: "jetton-order", RateSource: "test_sheet", ExpiresAt: time.Now().Add(time.Minute)}, nil
}

func TestTONUSDTWithdrawalOrderFunds(t *testing.T) {
	ctx := context.Background()
	db, _ := userDatabase(t, "jetton_hold")
	cfg := &wd.Config{EnableTONUSDT: true, TONPreview: &chainassets.TONWithdrawalConfig{Treasury: "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212", TonAPIURL: "https://testnet.tonapi.io", FeeBudgetNano: 1000000, JettonFeeBudgetNano: 5000000}, MinUSD: "0.01", MaxUSD: "10", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
	if err := cfg.Check("local", "dev"); err != nil {
		t.Fatal(err)
	}
	s, _ := fundedWithdrawalService(t, db, jettonOrderQuote{}, cfg)
	a := user.Actor{UserID: 1, AuthVersion: 1}
	recipient := "0:100769e6dae579cfbc5ca1637c88d6c83a6c2195b3e571f1e35f20b45b2fa4d0"
	var ids [2]int64
	for i := range ids {
		q, err := s.QuoteAsset(ctx, a, chainassets.TONDepositTestUSDT, recipient, "5.00")
		if err != nil {
			t.Fatal(err)
		}
		orig, err := s.Detail(ctx, 1, q.Id)
		if err != nil || orig.TonJettonReceipt != "existing" || orig.TonJettonFundingNano.Int64 != 2352 || !orig.GasUsdPerCoin.Decimal.Equal(decimal.NewFromInt(10)) || orig.TonStorageRule != wd.TONUSDTSuccessRule || orig.HoldId.Valid {
			t.Fatal(orig, err)
		}
		ids[i] = q.Id
	}
	if _, err := s.Confirm(ctx, a, ids[0], ""); err == nil {
		t.Fatal("missing storage authorization")
	}
	if _, err := s.ConfirmOrder(ctx, a, ids[0], "", "unknown"); err == nil {
		t.Fatal("accepted different storage rule")
	}
	if _, err := s.ConfirmOrder(ctx, a, ids[0], "", wd.TONUSDTSuccessRule); err == nil {
		t.Fatal("missing failed-network-fee authorization")
	}
	type result struct {
		id  int64
		err error
	}
	results := make(chan result, 2)
	for _, id := range ids {
		go func() {
			_, err := s.ConfirmOrder(ctx, a, id, wd.TONUSDTFailureRule, wd.TONUSDTSuccessRule)
			results <- result{id, err}
		}()
	}
	var heldID int64
	var refused int
	for range ids {
		r := <-results
		if r.err == nil {
			heldID = r.id
		} else if errors.Is(r.err, account.ErrInsufficientBalance) {
			refused++
		} else {
			t.Fatal(r.err)
		}
	}
	if heldID == 0 || refused != 1 {
		t.Fatal("expected exactly one hold and one insufficient balance")
	}
	held, err := s.ConfirmOrder(ctx, a, heldID, wd.TONUSDTFailureRule, wd.TONUSDTSuccessRule)
	if err != nil || held.Status != wd.Ready || !held.HoldId.Valid {
		t.Fatal(held, err)
	}
	if _, err = s.AuthorizeTON(ctx, heldID, recipient, "5.00", nil, nil); !errors.Is(err, chainsend.ErrConflict) {
		t.Fatal("native signer accepted Jetton", err)
	}
	if _, err = db.Exec("UPDATE usd_withdrawal SET ton_jetton_funding_nano=fee_atoms WHERE id=?", heldID); err == nil {
		t.Fatal("accepted storage above the combined limit")
	}
	cfg.EnableTONUSDT = false
	for range 2 {
		r, e := s.Cancel(ctx, a, heldID)
		if e != nil || r.Status != wd.Cancelled {
			t.Fatal(r, e)
		}
	}
	var amount, heldAmount decimal.Decimal
	var holds, sends int
	err = db.QueryRow("SELECT balance,held_balance,(SELECT COUNT(*) FROM account_hold),(SELECT COUNT(*) FROM chain_send_intent) FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&amount, &heldAmount, &holds, &sends)
	if err != nil || amount.StringFixed(2) != "5.00" || !heldAmount.IsZero() || holds != 1 || sends != 0 {
		t.Fatal(amount, heldAmount, holds, sends, err)
	}
	// Verify the downgrade fails atomically with real orders, retaining their original terms.
	for _, name := range []string{"000064_ton_usdt_withdrawal_failure", "000062_ton_usdt_withdrawal_order"} {
		down, err := os.ReadFile("../../manifest/sql/diff/business/" + name + ".down.sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(string(down)); err == nil {
			t.Fatal("downgrade discarded Jetton order terms", name)
		}
	}
	row, err := s.Detail(ctx, 1, heldID)
	if err != nil || row.TonJettonFundingNano.Int64 != 2352 || row.TonStorageRule != wd.TONUSDTSuccessRule || row.FailureFeeRule != wd.TONUSDTFailureRule {
		t.Fatal(row, err)
	}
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
	for _, version := range []uint{58, 59, 60, 61, 62, 63, 64, 63, 62, 61, 60, 59, 58, 59} {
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

type tonSigningQuote struct {
	tonHoldQuoter
	rate decimal.Decimal
}

func (q *tonSigningQuote) PreviewTONWithdrawal(ctx context.Context, user int64, cfg chainassets.TONWithdrawalConfig, recipient, key string, total decimal.Decimal) (chainassets.TONWithdrawalPreview, error) {
	result, err := q.tonHoldQuoter.PreviewTONWithdrawal(ctx, user, cfg, recipient, key, total)
	result.Seqno, result.Subwallet, result.ValidUntil = 11, wallet.DefaultSubwallet, uint32(time.Now().Add(4*time.Minute).Unix())
	result.USDPerTON = q.rate
	result.RecipientState = "active"
	return result, err
}

func TestTONWithdrawalSigningRequiresOriginalHold(t *testing.T) {
	ctx := context.Background()
	db, _ := userDatabase(t, "ton_order_sign")
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	address, err := wallet.AddressFromPubKey(pub, wallet.V4R2, wallet.DefaultSubwallet)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &wd.Config{EnableTON: true, TONPreview: &chainassets.TONWithdrawalConfig{Treasury: address.StringRaw(), TonAPIURL: "https://testnet.tonapi.io", FeeBudgetNano: 1000000}, MinUSD: "0.11", MaxUSD: "0.11", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
	q := &tonSigningQuote{rate: decimal.NewFromInt(10)}
	s, tx := fundedWithdrawalService(t, db, q, cfg)
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	recipient := tonProposal("unused", 11).Recipient
	newOrder := func() int64 {
		t.Helper()
		row, e := s.QuoteAsset(ctx, actor, chainassets.TONTestnetNative, recipient, "0.11")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = s.Confirm(ctx, actor, row.Id, wd.TONNativeFeeRule); e != nil {
			t.Fatal(e)
		}
		return row.Id
	}
	out := tonSender(t, db, tx, chainsend.Wallet{PublicKey: pub, SubwalletID: wallet.DefaultSubwallet}, nil, tonSendBroadcast(tonNoBroadcast))
	original := newOrder()
	auth := func(id int64, k ed25519.PrivateKey) error {
		_, e := s.AuthorizeTON(ctx, id, recipient, "0.11", k, out)
		return e
	}
	if err = auth(original, nil); !errors.Is(err, chainsend.ErrInvalidSignature) {
		t.Fatal("signer mismatch", err)
	}
	if _, err = s.AuthorizeTON(ctx, original, recipient, "0.12", key, out); !errors.Is(err, chainsend.ErrConflict) {
		t.Fatal("changed original terms", err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- auth(original, key) }()
	}
	for range 2 {
		if err = <-results; err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.Cancel(ctx, actor, original); err == nil {
		t.Fatal("cancelled signed order")
	}
	other := newOrder()
	if err = auth(other, key); !errors.Is(err, chainsend.ErrSeqnoReserved) {
		t.Fatal("shared signing seqno", err)
	}
	row, err := s.Detail(ctx, 1, other)
	if err != nil || row.Status != wd.Ready || row.TonIntentId.Valid {
		t.Fatal("seqno conflict changed second order", err)
	}
	q.rate = decimal.NewFromInt(11)
	if err = auth(other, key); err != nil {
		t.Fatal(err)
	}
	row, err = s.Detail(ctx, 1, other)
	if err != nil || row.Status != wd.Requote {
		t.Fatal("price change", err)
	}
	var sends int
	var frozen decimal.Decimal
	if err = db.QueryRow("SELECT (SELECT COUNT(*) FROM chain_send_intent), held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&sends, &frozen); err != nil || sends != 1 || frozen.String() != "0.11" {
		t.Fatal(sends, frozen, err)
	}
}

func TestJettonWithdrawalRequotesBeforeSigning(t *testing.T) {
	ctx := context.Background()
	db, _ := userDatabase(t, "jetton_requote")
	cfg := &wd.Config{EnableTONUSDT: true, TONPreview: &chainassets.TONWithdrawalConfig{Treasury: "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212", TonAPIURL: "https://testnet.tonapi.io", FeeBudgetNano: 1000000, JettonFeeBudgetNano: 5000000}, MinUSD: "0.01", MaxUSD: "5", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
	svc, _ := fundedWithdrawalService(t, db, jettonOrderQuote{}, cfg)
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	dst := "0:100769e6dae579cfbc5ca1637c88d6c83a6c2195b3e571f1e35f20b45b2fa4d0"
	for _, scenario := range []string{"storage-only authorization", "previously zero storage", "different original rate"} {
		t.Run(scenario, func(t *testing.T) {
			r, err := svc.QuoteAsset(ctx, actor, chainassets.TONDepositTestUSDT, dst, "1.00")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = svc.ConfirmOrder(ctx, actor, r.Id, "", wd.TONUSDTStorageRule); err == nil {
				t.Fatal("storage-only consent accepted")
			}
			if _, err = svc.ConfirmOrder(ctx, actor, r.Id, wd.TONUSDTFailureRule, wd.TONUSDTSuccessRule); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "storage-only authorization":
				// An already-held business 62 order has no success-fee terms.
				mustExec(t, db, "UPDATE usd_withdrawal SET ton_storage_rule=?,failure_fee_rule='' WHERE id=?", wd.TONUSDTStorageRule, r.Id)
			case "previously zero storage":
				mustExec(t, db, "UPDATE usd_withdrawal SET ton_jetton_funding_nano=0 WHERE id=?", r.Id)
			case "different original rate":
				mustExec(t, db, "UPDATE usd_withdrawal SET gas_usd_per_coin=9 WHERE id=?", r.Id)
			}
			got, err := svc.AuthorizeTONUSDT(ctx, r.Id, dst, "1.00", nil, nil)
			if err != nil || got.Status != wd.Requote || got.TonIntentId.Valid || got.TxSignature != "" {
				t.Fatal(got, err)
			}
			var available, held decimal.Decimal
			if err = db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&available, &held); err != nil || !available.Equal(decimal.NewFromInt(5)) || !held.IsZero() {
				t.Fatal(available, held, err)
			}
		})
	}
	down, err := os.ReadFile("../../manifest/sql/diff/business/000063_ton_usdt_withdrawal_execution.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(down)); err == nil {
		t.Fatal("destructive downgrade accepted")
	}
}
