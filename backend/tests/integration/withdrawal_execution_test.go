//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/internal/sendprobe"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	sendmodel "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	users "github.com/0xabcd-k/DexWallet/backend/model/user"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func withdrawalFixture(t *testing.T, db *sql.DB, q wd.Quoter, sender string) (*wd.Service, *transaction.Runner) {
	t.Helper()
	cfg := &wd.Config{Treasury: sender, EnableUSDC: true, TestUSDTMint: liveTestUSDTMint, MinUSD: "5", MaxUSD: "5", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
	return fundedWithdrawalService(t, db, q, cfg)
}
func fundedWithdrawalService(t *testing.T, db *sql.DB, q wd.Quoter, cfg *wd.Config) (*wd.Service, *transaction.Runner) {
	t.Helper()
	conn := sqlx.NewSqlConnFromDB(db)
	tx := transaction.New(db)
	ledger := account.New(accounts.NewUserAccountModel(conn))
	service := wd.New(conn, tx, user.New(users.NewUserModel(conn), users.NewEmailIdentityModel(conn), users.NewTelegramIdentityModel(conn), tx), ledger, q, cfg)
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM user WHERE id=1").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		err := tx.TransactCtx(context.Background(), func(ctx context.Context, s sqlx.Session) error {
			if _, e := s.ExecCtx(ctx, "INSERT INTO user(id,nickname) VALUES(1,'Devnet payer')"); e != nil {
				return e
			}
			five := decimal.NewFromInt(5)
			_, e := ledger.Post(ctx, s, account.Posting{Source: account.Source{Type: account.BusinessDeposit, ID: 501, Action: account.ActionPost}, Entries: []account.Entry{{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: five}, account.Credit(1, accounts.KindUSD, five)}})
			return e
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return service, tx
}

func originalWithdrawal(t *testing.T, db *sql.DB, s *wd.Service, assetID, recipient, rule string) int64 {
	t.Helper()
	return originalWithdrawalAmount(t, db, s, assetID, recipient, rule, "5.00")
}
func originalWithdrawalAmount(t *testing.T, db *sql.DB, s *wd.Service, assetID, recipient, rule, amount string) int64 {
	t.Helper()
	return originalWithdrawalRequest(t, db, s, wd.QuoteRequest{AssetID: assetID, Recipient: recipient, TotalUSD: amount}, rule)
}
func originalWithdrawalRequest(t *testing.T, db *sql.DB, s *wd.Service, request wd.QuoteRequest, rule string) int64 {
	t.Helper()
	ctx := context.Background()
	a := user.Actor{UserID: 1, AuthVersion: 1}
	var id sql.NullInt64
	if err := db.QueryRow("SELECT MAX(id) FROM usd_withdrawal").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if !id.Valid {
		r, e := s.QuoteOrder(ctx, a, request)
		if e != nil {
			t.Fatal(e)
		}
		id.Int64 = r.Id
	}
	failure, storage := rule, ""
	if request.AssetID == chainassets.TONDepositTestUSDT {
		failure, storage = wd.TONUSDTFailureRule, rule
	}
	r, e := s.ConfirmOrder(ctx, a, id.Int64, failure, storage)
	if e != nil || r.Recipient != request.Recipient || r.AssetId != request.AssetID || r.TotalUsd.StringFixed(2) != request.TotalUSD {
		t.Fatal("original order", e)
	}
	return id.Int64
}

type executionQuote struct{ terms chainassets.WithdrawalTerms }

func (q *executionQuote) QuoteWithdrawal(context.Context, int64, string, string, string, decimal.Decimal) (chainassets.WithdrawalTerms, error) {
	return q.terms, nil
}

func TestSolWithdrawalExecutionRecovery(t *testing.T) {
	ctx := context.Background()
	db, _ := userDatabase(t, "wd_sol_execution")
	capture := solPayoutCapture(t)
	pub, key, e := ed25519.GenerateKey(nil)
	if e != nil {
		t.Fatal(e)
	}
	sender := base58.Encode(pub)
	block := chainassets.SolanaBlock{Blockhash: capture.Intent.Blockhash, LastValidBlockHeight: capture.Intent.LastValidHeight}
	q := &executionQuote{chainassets.WithdrawalTerms{Rate: decimal.RequireFromString("833333.333333333333"), NetAtoms: decimal.RequireFromString(capture.Intent.Lamports), FeeAtoms: decimal.NewFromInt(5000), RateSource: "test_sheet", RateVersion: "fixture", ExpiresAt: time.Now().Add(time.Minute), Block: block}}
	s, tx := withdrawalFixture(t, db, q, sender)
	conn := sqlx.NewSqlConnFromDB(db)
	_, src := receiptFixtureSource(t, "sol")
	receipts := chainreceipt.New(conn, tx, src)
	node := &payoutRPC{block: block, height: block.LastValidBlockHeight}
	engine, e := chainsend.NewSolana(conn, sender, node, receipts)
	if e != nil {
		t.Fatal(e)
	}
	engine.WithWithdrawalSettlement(s.SettleSolana, s.FailSolana)
	id := originalWithdrawal(t, db, s, chainassets.SolanaDevnetSOL, capture.Intent.Recipient, wd.FailedFeeRule)
	auth := func() error {
		_, err := s.AuthorizeSolana(ctx, id, capture.Intent.Recipient, "5.00", key, engine)
		return err
	}
	q.terms.FeeAtoms = q.terms.FeeAtoms.Add(decimal.NewFromInt(1))
	if e = auth(); e != nil {
		t.Fatal(e)
	}
	checkFunds := func(status, available, held string) {
		t.Helper()
		row, e := s.Detail(ctx, 1, id)
		if e != nil || row.Status != status {
			t.Fatal(row, e)
		}
		var a, h decimal.Decimal
		if e = db.QueryRow("SELECT balance,held_balance FROM user_account WHERE kind='usd_balance' AND user_id=1").Scan(&a, &h); e != nil || a.String() != available || h.String() != held {
			t.Fatal(a, h, e)
		}
	}
	checkFunds(wd.Requote, "5", "0")
	q.terms.FeeAtoms = decimal.NewFromInt(5000)
	a := user.Actor{UserID: 1, AuthVersion: 1}
	row, e := s.Quote(ctx, a, capture.Intent.Recipient, "5")
	if e != nil {
		t.Fatal(e)
	}
	id = row.Id
	if _, e = s.Confirm(ctx, a, id, wd.FailedFeeRule); e != nil {
		t.Fatal(e)
	}
	// Model a submitted order that risk routed to manual review.
	mustExec(t, db, "INSERT INTO admin_user(id,email,password_hash) VALUES(1,'reviewer@example.test','unused')")
	mustExec(t, db, "UPDATE usd_withdrawal SET status='pending_review',risk_decision='review' WHERE id=?", id)
	review := func() (changed bool, err error) {
		err = tx.TransactCtx(ctx, func(ctx context.Context, ss sqlx.Session) error {
			_, w, e := s.ReviewInSession(ctx, ss, id, 1, wd.Approve, "approved in test")
			changed = w
			return e
		})
		return
	}
	if changed, e := review(); e != nil || !changed {
		t.Fatal(changed, e)
	}
	mustExec(t, db, "UPDATE user SET payment_restricted_until=DATE_ADD(UTC_TIMESTAMP(),INTERVAL 1 DAY) WHERE id=1")
	if e = auth(); e == nil {
		t.Fatal("signed during rebind restriction")
	}
	mustExec(t, db, "UPDATE user SET payment_restricted_until=NULL WHERE id=1")
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- auth() }()
	}
	for range 2 {
		if e = <-results; e != nil {
			t.Fatal(e)
		}
	}
	checkFunds(wd.Executing, "0", "5")
	if _, e = s.Cancel(ctx, a, id); e == nil {
		t.Fatal("released signed payout")
	}
	row, e = s.Detail(ctx, 1, id)
	if e != nil {
		t.Fatal(e)
	}
	var sends int
	node.submit = func(wire []byte) error { sends++; return chainsend.ErrOutcomeUnknown }
	src.proof = chainassets.SolanaEvidence{Transaction: json.RawMessage("null"), Status: json.RawMessage(`{"context":{"slot":100},"value":[null]}`)}
	request := chainsend.SolanaWithdrawalKey(id)
	if _, e = engine.Step(ctx, request); !errors.Is(e, chainsend.ErrOutcomeUnknown) {
		t.Fatal(e)
	}
	checkFunds(wd.Executing, "0", "5")
	// The original transaction subsequently appears; replace only the wallet and signature in a captured Devnet proof.
	src.proof = capture.Evidence
	raw := strings.ReplaceAll(string(src.proof.Transaction), capture.Intent.Sender, sender)
	raw = strings.ReplaceAll(raw, capture.Intent.Signature, row.TxSignature)
	src.proof.Transaction = json.RawMessage(strings.Replace(raw, "1003000", "1002999", 1))
	if _, e = engine.Step(ctx, request); !errors.Is(e, chainreceipt.ErrInvalidEvidence) {
		t.Fatal("net balance mismatch", e)
	}
	checkFunds(wd.Executing, "0", "5")
	src.proof.Transaction = json.RawMessage(raw)
	engine, e = chainsend.NewSolana(conn, sender, node, receipts)
	if e != nil {
		t.Fatal(e)
	}
	engine.WithWithdrawalSettlement(s.SettleSolana, s.FailSolana)
	p, e := engine.Find(ctx, request)
	if e != nil {
		t.Fatal(e)
	}
	bad := capture.Receipt
	bad.Transaction.Signature, bad.Transaction.FeePayer, bad.Event.SourceOwner, bad.Event.SourceAccount = row.TxSignature, sender, sender, sender
	bad.Transaction.FeeAtoms = "1"
	if e = s.SettleSolana(ctx, p, bad); !errors.Is(e, chainsend.ErrConflict) {
		t.Fatal(e)
	}
	checkFunds(wd.Executing, "0", "5")
	stopAfterLedger := errors.New("worker stopped before marking payout")
	engine.WithWithdrawalSettlement(func(ctx context.Context, p *sendmodel.SolanaPayout, proof chainreceipt.Receipt) error {
		if err := s.SettleSolana(ctx, p, proof); err != nil {
			return err
		}
		return stopAfterLedger
	}, s.FailSolana)
	if _, e = engine.Step(ctx, request); !errors.Is(e, stopAfterLedger) {
		t.Fatal(e)
	}
	checkFunds(wd.Completed, "0", "0")
	p, e = engine.Find(ctx, request)
	if e != nil || p.State == chainsend.SolanaConfirmed {
		t.Fatal(p, e)
	}
	engine.WithWithdrawalSettlement(s.SettleSolana, s.FailSolana)
	for range 2 {
		if _, e = engine.Step(ctx, request); e != nil {
			t.Fatal(e)
		}
	}
	checkFunds(wd.Completed, "0", "0")
	if changed, e := review(); e != nil || changed {
		t.Fatal("repeat approval after settlement", changed, e)
	}
	var vouchers int
	if e = db.QueryRow("SELECT COUNT(*) FROM ledger_voucher WHERE business_type='withdrawal' AND business_id=? AND action='consume'", id).Scan(&vouchers); e != nil || vouchers != 1 || sends != 1 {
		t.Fatal(vouchers, sends, e)
	}
}

// Explicit live test: a retained, locked registry is required. Restarting with the same
// state file always inspects the original local order. No new order is created on retry.
func TestSolWithdrawalDevnetRoundTrip(t *testing.T) {
	runDevnetWithdrawal(t, chainassets.SolanaDevnetSOL)
}
func TestUSDCWithdrawalDevnetRoundTrip(t *testing.T) {
	runDevnetWithdrawal(t, chainassets.SolanaDevnetUSDC)
}
func TestSolanaTestUSDTWithdrawalDevnetRoundTrip(t *testing.T) {
	runDevnetWithdrawal(t, chainassets.SolanaDevnetTestUSDTPrefix+liveTestUSDTMint)
}
func runDevnetWithdrawal(t *testing.T, assetID string) {
	prefix, label, rule, sender, recipient, net := "DEXWALLET_TEST_SOL_WITHDRAWAL", "wd_sol_live", wd.FailedFeeRule, wdTreasury, wdRecipient, "49995000"
	mint, token := chainassets.SolanaTokenMint(assetID)
	var fixtureMint string
	rates := []chainassets.DepositQuoteRate{{AssetID: chainassets.SolanaDevnetSOL, USDPerCoin: "100", EstimatedGas: "0.000005"}}
	switch assetID {
	case chainassets.SolanaDevnetUSDC:
		prefix, label, rule, sender, recipient, net = "DEXWALLET_TEST_USDC_WITHDRAWAL", "wd_usdc_live", wd.USDCFailedFeeRule, wdRecipient, wdTreasury, "4999500"
		rates = append(rates, chainassets.DepositQuoteRate{AssetID: assetID, USDPerCoin: "1", EstimatedGas: "0"})
	case chainassets.SolanaDevnetTestUSDTPrefix + liveTestUSDTMint:
		prefix, label, rule, sender, recipient, net = "DEXWALLET_TEST_USDT_WITHDRAWAL", "wd_usdt_live", wd.TestUSDTFailedFeeRule, wdRecipient, wdTreasury, "5101530"
		fixtureMint = liveTestUSDTMint
		rates = append(rates, chainassets.DepositQuoteRate{AssetID: assetID, USDPerCoin: "0.98", EstimatedGas: "0"})
	case chainassets.SolanaDevnetSOL:
	default:
		t.Fatal("unconfigured live asset")
	}
	state := os.Getenv(prefix + "_STATE")
	if state == "" {
		t.Skip("explicit retained Devnet run only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	isolated, e := sendprobe.OpenSendDatabase(state, label, true)
	if e != nil {
		t.Fatal(e)
	}
	defer isolated.Close()
	now := time.Now().Unix()
	chain, e := chainassets.New(chainassets.Config{Timeout: 20 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: "https://api.devnet.solana.com", TestUSDTContract: fixtureMint}}, DepositQuotes: &chainassets.DepositQuoteConfig{Version: "withdraw-live", AsOf: now - 10, ValidUntil: now + 300, Assets: rates}}, wdTestLimiter{})
	if e != nil {
		t.Fatal(e)
	}
	defer chain.Close()
	s, tx := withdrawalFixture(t, isolated.DB, chain, sender)
	newRecipient := os.Getenv(prefix + "_FIRST_RECEIPT_RECIPIENT")
	if token && newRecipient != "" {
		recipient = newRecipient
	}
	id := originalWithdrawal(t, isolated.DB, s, assetID, recipient, rule)
	conn := sqlx.NewSqlConnFromDB(isolated.DB)
	rc := chainreceipt.New(conn, tx, chain)
	payout, e := chainsend.NewSolana(conn, sender, chain, rc)
	if e != nil {
		t.Fatal(e)
	}
	payout.WithWithdrawalSettlement(s.SettleSolana, s.FailSolana)
	r, e := s.Detail(ctx, 1, id)
	if e != nil {
		t.Fatal(e)
	}
	if token && newRecipient != "" {
		if r.CreateAta != 1 || !r.FirstReceiptFeeAtoms.IsPositive() {
			t.Fatal("expected a first-receipt authorization")
		}
		dollars := decimal.NewFromInt(5).Sub(r.FeeAtoms.Add(r.FirstReceiptFeeAtoms).Shift(-9).Mul(wd.GasRate(r)))
		quoted, _ := dollars.Shift(6).QuoRem(r.UsdPerCoin, 0)
		net = quoted.String()
	}
	if r.Status == wd.Ready {
		if r.NetAtoms.String() != net || r.FeeAtoms.String() != "5000" {
			t.Fatal("test spend differs from fixed authorization")
		}
		raw, e := os.ReadFile(os.Getenv(prefix + "_KEY_FILE"))
		if e != nil {
			t.Fatal(e)
		}
		defer clear(raw)
		var key ed25519.PrivateKey
		if e = json.Unmarshal(raw, &key); e != nil {
			t.Fatal("invalid Devnet CLI key")
		}
		defer clear(key)
		r, e = s.AuthorizeAsset(ctx, id, assetID, recipient, "5.00", key, payout)
		if e != nil {
			t.Fatal(e)
		}
	}
	if r.Status != wd.Executing && r.Status != wd.Completed {
		t.Fatal(r.Status)
	}
	t.Logf("original withdrawal id=%d signature=%s", id, r.TxSignature)
	recovery, e := chainsend.NewSolanaRecovery(isolated.DB, chain, rc, chainsend.SolanaRecoveryConfig{Sender: sender, RecoveryPolicy: chainsend.RecoveryPolicy{Workers: 1, PollInterval: time.Second, RetryInterval: 2 * time.Second, OperationTimeout: 25 * time.Second, LeaseDuration: 40 * time.Second, MaxAttempts: 40}})
	if e != nil {
		t.Fatal(e)
	}
	recovery.WithWithdrawalSettlement(s.SettleSolana, s.FailSolana)
	for r.Status != wd.Completed {
		_, e = recovery.RunOne(ctx)
		if e != nil && !errors.Is(e, chainreceipt.ErrUnconfirmed) && !errors.Is(e, chainsend.ErrOutcomeUnknown) {
			t.Fatal(e)
		}
		r, e = s.Detail(ctx, 1, id)
		if e != nil {
			t.Fatal(e)
		}
		if r.Status != wd.Completed {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(2 * time.Second):
			}
		}
	}
	p, e := payout.Step(ctx, chainsend.SolanaWithdrawalKey(id))
	if e != nil {
		t.Fatal(e)
	}
	req := chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: assetID, Signature: r.TxSignature, Recipient: recipient, Atoms: net}
	var stored chainreceipt.Stored
	if token {
		var funding int64
		req.Instruction = int(p.CreateAta)
		stored, funding, e = rc.RecordWithdrawalTokenPayout(ctx, req, sender, p.Blockhash, mint)
		if funding != p.AtaFundingLamports || (r.CreateAta == 1 && (!r.ActualAtaFunding.Valid || funding != r.ActualAtaFunding.Int64)) || (r.CreateAta == 0 && funding != 0) {
			t.Fatal("unexpected ATA funding")
		}
	} else {
		stored, e = rc.RecordSolanaPayout(ctx, req, sender, p.Blockhash)
	}
	proof := stored.Receipt
	if e != nil {
		t.Fatal(e)
	}
	if token {
		altered := proof
		altered.Event.Mint = ""
		if err := s.SettleSolana(ctx, p, altered); !errors.Is(err, chainsend.ErrConflict) {
			t.Fatal("settlement accepted a receipt without the original token mint", err)
		}
	}
	if err := s.SettleSolana(ctx, p, proof); err != nil {
		t.Fatal("replaying final settlement", err)
	}
	var vouchers int
	var available, held decimal.Decimal
	if e = isolated.DB.QueryRow("SELECT COUNT(*) FROM ledger_voucher WHERE business_type='withdrawal' AND business_id=? AND action='consume'", id).Scan(&vouchers); e != nil {
		t.Fatal(e)
	}
	if e = isolated.DB.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&available, &held); e != nil {
		t.Fatal(e)
	}
	expectedReturn := decimal.Zero
	if r.CreateAta == 1 {
		expectedReturn = r.TotalUsd.Sub(wd.SolTokenFundedDebit(r, p.AtaFundingLamports))
		t.Logf("ATA funding lamports=%d authorized=%s returned USD=%s", p.AtaFundingLamports, r.FirstReceiptFeeAtoms, expectedReturn)
	}
	if vouchers != 1 || !available.Equal(expectedReturn) || !held.IsZero() || proof.Event.Atoms != net || proof.Transaction.FeeAtoms != "5000" || p.Signature != r.TxSignature || p.State != chainsend.SolanaConfirmed {
		t.Fatal("final ledger and receipt differ")
	}
	t.Logf("finalized slot=%d net_atoms=%s fee_lamports=%s signature=%s send_attempts=%d consume_vouchers=%d available=%s held=%s", proof.Transaction.Slot, proof.Event.Atoms, proof.Transaction.FeeAtoms, p.Signature, p.Attempts, vouchers, available, held)
}

func TestSolWithdrawalMigration(t *testing.T) {
	t.Run("legacy_signed", func(t *testing.T) { withdrawalMigration(t, "legacy") })
	t.Run("accepted_failure_terms", func(t *testing.T) { withdrawalMigration(t, "terms") })
	t.Run("test_usdt_rate", func(t *testing.T) { withdrawalMigration(t, "usdt") })
	t.Run("usdc_rate", func(t *testing.T) { withdrawalMigration(t, "usdc") })
}

func withdrawalMigration(t *testing.T, scenario string) {
	ctx := context.Background()
	label := "wd_sol_schema_" + scenario
	name, dsn, db, err := testRun.NewDatabase(ctx, label)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, v := range []uint{49, 50, 49, 50, 51, 50, 51, 52, 51, 52, 53, 52, 53, businessSchemaVersion} {
		if err = m.Migrate(v); err != nil {
			t.Fatal(v, err)
		}
	}
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	sender := base58.Encode(pub)
	intent := solPayoutCapture(t).Intent
	block := chainassets.SolanaBlock{Blockhash: intent.Blockhash, LastValidBlockHeight: intent.LastValidHeight}
	q := &executionQuote{chainassets.WithdrawalTerms{Rate: decimal.NewFromInt(100), NetAtoms: decimal.NewFromInt(49995000), FeeAtoms: decimal.NewFromInt(5000), RateSource: "test_sheet", RateVersion: "migration", ExpiresAt: time.Now().Add(time.Minute), Block: block}}
	s, tx := withdrawalFixture(t, db, q, sender)
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	if scenario == "usdc" || scenario == "usdt" {
		assetID, target := chainassets.SolanaDevnetUSDC, uint(51)
		if scenario == "usdt" {
			assetID, target = chainassets.SolanaDevnetTestUSDTPrefix+liveTestUSDTMint, 52
		}
		q.terms.GasRate = decimal.NewFromInt(100)
		q.terms.Rate = decimal.NewFromInt(1)
		q.terms.NetAtoms = decimal.NewFromInt(4999500)
		r, e := s.QuoteAsset(ctx, actor, assetID, wdRecipient, "5")
		if e != nil {
			t.Fatal(e)
		}
		if err := m.Migrate(target); err == nil {
			t.Fatal("downgrade lost token terms")
		}
		// The downgrade runs through older schemas before their asset constraint rejects this row.
		var savedAsset string
		var rate, gasRate decimal.Decimal
		e = db.QueryRow("SELECT asset_id,usd_per_coin,gas_usd_per_coin FROM usd_withdrawal WHERE id=?", r.Id).Scan(&savedAsset, &rate, &gasRate)
		if e != nil || savedAsset != assetID || !rate.Equal(q.terms.Rate) || !gasRate.Equal(q.terms.GasRate) {
			t.Fatal("lost separate rates", savedAsset, rate, gasRate, e)
		}
		return
	}
	old, err := s.Quote(ctx, actor, wdRecipient, "5")
	if err != nil {
		t.Fatal(err)
	}
	id := old.Id
	if scenario == "terms" {
		if _, err := s.Confirm(ctx, actor, id, wd.FailedFeeRule); err != nil {
			t.Fatal(err)
		}
		if err := m.Migrate(50); err == nil {
			t.Fatal("downgrade erased authorized failure terms")
		}
		var rule string
		var hold sql.NullInt64
		err = db.QueryRow("SELECT failure_fee_rule,hold_id FROM usd_withdrawal WHERE id=?", id).Scan(&rule, &hold)
		if err != nil || rule != wd.FailedFeeRule || !hold.Valid {
			t.Fatal("fee authorization or hold was lost", rule, hold, err)
		}
		return
	}
	mustExec(t, db, "UPDATE usd_withdrawal SET failure_fee_rule='' WHERE id=?", id)
	if _, err = s.Confirm(ctx, actor, id, ""); err != nil {
		t.Fatal(err)
	}
	conn := sqlx.NewSqlConnFromDB(db)
	_, src := receiptFixtureSource(t, "sol")
	engine, err := chainsend.NewSolana(conn, sender, &payoutRPC{block: block}, chainreceipt.New(conn, tx, src))
	if err != nil {
		t.Fatal(err)
	}
	engine.WithWithdrawalSettlement(s.SettleSolana, s.FailSolana)
	r, err := s.AuthorizeSolana(ctx, id, wdRecipient, "5.00", key, engine)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Migrate(50); err != nil {
		t.Fatal("business 50 order lost on downgrade", err)
	}
	if err = m.Migrate(49); err == nil {
		t.Fatal("downgrade erased signed withdrawal")
	}
	var status, sig string
	var payoutID int64
	err = db.QueryRow("SELECT status,tx_signature,solana_payout_id FROM usd_withdrawal WHERE id=?", id).Scan(&status, &sig, &payoutID)
	if err != nil || status != wd.Executing || sig != r.TxSignature || payoutID != r.SolanaPayoutId.Int64 {
		t.Fatal(status, sig, payoutID, err)
	}
}
