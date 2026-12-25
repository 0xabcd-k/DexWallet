//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func TestAdminSolCredit(t *testing.T) {
	const name = "admin_sol_credit"
	ctx, db, ledger, s, _ := settlementFixture(t, name, false)
	admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer'),(2,'beneficiary')")
	if _, err := ledger.post(funding(900, 1, "1.00")); err != nil {
		t.Fatal(err)
	}
	userIdx, err := s.Idx(bo.Product, 2)
	if err != nil {
		t.Fatal(err)
	}
	address := func() (string, ed25519.PrivateKey) {
		pub, key, err := ed25519.GenerateKey(nil)
		if err != nil {
			t.Fatal(err)
		}
		return base58.Encode(pub), key
	}
	wallet, key := address()
	collector, _ := address()
	payer, sponsor := address()
	const sol = chainassets.SolanaDevnetSOL
	_, node := refundRPC(t, chainassets.DepositPreview{AssetID: sol, WalletAddress: wallet, FeePayer: payer, Recipient: collector})
	now := time.Now().Unix()
	chain, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: node.url}}, DepositQuotes: &chainassets.DepositQuoteConfig{
		Version: "credit", AsOf: now - 5, ValidUntil: now + 300, SolanaSOL: &chainassets.SolanaDepositFeeConfig{Recipient: collector, FeePayer: payer},
		SolanaSOLReviewAfter: time.Minute, SolanaSOLBeneficiary: true, Assets: []chainassets.DepositQuoteRate{{AssetID: sol, USDPerCoin: "3000", EstimatedGas: "0"}},
	}}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	q, err := chain.PreviewBeneficiaryDeposit(ctx, 1, chainassets.DepositBeneficiary{UserID: 2, Idx: userIdx}, sol, "1.00", wallet)
	if err != nil {
		t.Fatal(err)
	}
	q.QuoteIdx, q.MaxGas = strings.Repeat("a", 32), q.EstimatedGas
	if err = deposit.OfferSolGasReserve(ctx, ledger.accounts, 1, &q); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(q)
	at := time.Now().UTC().Truncate(time.Millisecond)
	msg, err := base64.StdEncoding.DecodeString(q.SolMessage)
	if err != nil {
		t.Fatal(err)
	}
	signature := base58.Encode(ed25519.Sign(sponsor, msg))
	mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)", q.QuoteIdx, raw, time.UnixMilli(q.ExpiresAt).UTC(), at)
	mustExec(t, db, `INSERT INTO sol_deposit_order(id,quote_idx,order_idx,message_base64,message_sha256,last_valid_height,review_after,user_signature,accepted_at,execution_state,sponsor_policy,tx_signature,actual_lamports_fee,finalized_slot)
 VALUES(1,?,?,?,?,?,?,?,?,'finalized','devnet-sol-single-order-v1',?,10000,990)`, q.QuoteIdx, q.SolOrderIdx, q.SolMessage, q.MessageSHA256, q.SolLastValidHeight, time.UnixMilli(q.SolReviewAt).UTC(), base58.Encode(ed25519.Sign(key, msg)), at, signature)
	if err = ledger.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		return deposit.ReserveSolGas(ctx, tx, ledger.accounts, 1, 1, q, q.SolFailureFeeCapUSD)
	}); err != nil {
		t.Fatal(err)
	}
	get := func() bo.AdminException {
		t.Helper()
		items, more, _, e := s.AdminExceptions(ctx, admin, bo.ExceptionCredits, 1, false)
		if e != nil || more || len(items) != 1 {
			t.Fatal("missing confirmed deposit", e, items)
		}
		return items[0]
	}
	v := get()
	if !v.CanCredit || v.AmountUSD != "0.97" || v.UserIdx != userIdx || v.PayerIdx == v.UserIdx || v.GasUSD != "0.03" {
		t.Fatal("wrong beneficiary terms", v)
	}
	checkCreditTotals(t, ctx, s, admin, "0.97", "0.03", "0.00")
	req := bo.SolCreditRequest{Idx: v.Idx, OrderIdx: v.DepositOrderIdx, Signature: signature, UserIdx: userIdx, AmountUSD: v.AmountUSD, Reason: "reviewed original signature and beneficiary"}
	if _, err = s.CreditSolDeposit(ctx, bo.Actor{Realm: bo.Merchant, ID: 1}, req); err == nil {
		t.Fatal("merchant credited deposit")
	}
	mustExec(t, db, "UPDATE sol_deposit_order SET execution_state='failed'")
	if items, _, _, e := s.AdminExceptions(ctx, admin, bo.ExceptionCredits, 1, false); e != nil || len(items) != 0 {
		t.Fatal("failed deposit listed", e, items)
	}
	if _, err = s.CreditSolDeposit(ctx, admin, req); err == nil {
		t.Fatal("failed deposit credited")
	}
	mustExec(t, db, "UPDATE sol_deposit_order SET execution_state='finalized'")
	mustExec(t, db, "UPDATE deposit_quote_confirmation SET snapshot_json=JSON_SET(snapshot_json,'$.MerchantOrderIdx','reserved')")
	if items, _, _, e := s.AdminExceptions(ctx, admin, bo.ExceptionCredits, 1, false); e != nil || len(items) != 0 {
		t.Fatal("merchant deposit listed", e, items)
	}
	if _, err = s.CreditSolDeposit(ctx, admin, req); err == nil {
		t.Fatal("merchant receipt credited")
	}
	mustExec(t, db, "UPDATE deposit_quote_confirmation SET snapshot_json=JSON_SET(?, '$.Beneficiary.UserID',1)", string(raw))
	if get().CanCredit {
		t.Fatal("substituted beneficiary accepted")
	}
	changed := req
	changed.UserIdx = v.PayerIdx
	if _, err = s.CreditSolDeposit(ctx, admin, changed); err == nil {
		t.Fatal("signed beneficiary replaced by payer")
	}
	if _, err = deposit.CreditSol(ctx, ledger.tx, ledger.accounts, q.QuoteIdx, s.UserIdx.Encode); err == nil {
		t.Fatal("recovery credited a user other than the signed beneficiary")
	}
	mustExec(t, db, "UPDATE deposit_quote_confirmation SET snapshot_json=?", raw)
	if _, err = deposit.CreditSol(ctx, ledger.tx, ledger.accounts, q.QuoteIdx, nil); err == nil {
		t.Fatal("recovery credited a beneficiary without verifying their idx")
	}
	cfg, err := testenv.AdminConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT DATABASE()").Scan(&cfg.DBName); err != nil {
		t.Fatal(err)
	}
	if out, e := recoverSolDeposit(ctx, cfg.FormatDSN(), q.QuoteIdx, ""); e == nil || !strings.Contains(out, "DEXWALLET_ID_SECRET") {
		t.Fatal("missing beneficiary idx configuration", e, out)
	}
	mustExec(t, db, "UPDATE sol_deposit_order SET tx_signature=user_signature")
	changed = req
	changed.Signature = get().Signature
	if get().CanCredit {
		t.Fatal("missing sponsor signature accepted")
	}
	if _, err = s.CreditSolDeposit(ctx, admin, changed); err == nil {
		t.Fatal("invalid sponsor credited")
	}
	mustExec(t, db, "UPDATE sol_deposit_order SET tx_signature=?", signature)
	mustExec(t, db, "ALTER TABLE backoffice_audit ADD CONSTRAINT test_credit_audit CHECK (action<>'credit_sol_deposit' OR result<>'success')")
	if _, err = s.CreditSolDeposit(ctx, admin, req); err == nil || !strings.Contains(err.Error(), "test_credit_audit") {
		t.Fatal("missing atomic audit rollback", err)
	}
	mustExec(t, db, "ALTER TABLE backoffice_audit DROP CHECK test_credit_audit")
	ledgerBalance(t, ledger, 2, "0.00")
	if !get().CanCredit {
		t.Fatal("rollback lost pending credit")
	}
	checkCreditTotals(t, ctx, s, admin, "0.97", "0.03", "0.00")
	start := make(chan struct{})
	done := make(chan error, 3)
	for range 2 {
		go func() { <-start; _, e := s.CreditSolDeposit(ctx, admin, req); done <- e }()
	}
	go func() {
		<-start
		_, e := deposit.CreditSol(ctx, ledger.tx, ledger.accounts, q.QuoteIdx, s.UserIdx.Encode)
		done <- e
	}()
	close(start)
	for range 3 {
		if e := <-done; e != nil {
			t.Error(e)
		}
	}
	result, err := s.CreditSolDeposit(ctx, admin, req)
	if err != nil || result.UserIdx != userIdx || result.VoucherIdx == "" || result.AmountUSD != "0.97" {
		t.Fatal("credit replay", result, err)
	}
	if out, e := recoverSolDeposit(ctx, cfg.FormatDSN(), q.QuoteIdx, strings.Repeat("i", 32)); e != nil || !strings.Contains(out, "credited_usd=0.97") {
		t.Fatal("beneficiary CLI replay", e, out)
	}
	ledgerBalance(t, ledger, 1, "1.00")
	ledgerBalance(t, ledger, 2, "0.97")
	if items, _, _, e := s.AdminExceptions(ctx, admin, bo.ExceptionCredits, 1, false); e != nil || len(items) != 0 {
		t.Fatal("settled deposit remained in exception desk", items, e)
	}
	checkCreditTotals(t, ctx, s, admin, "1.97", "0.00", "0.00")
	line := checkCreditEvidence(t, ctx, s, admin, bo.ReconcileAvailable, userIdx, result.VoucherIdx, result.AmountUSD)
	if line.DepositOrderIdx != q.SolOrderIdx {
		t.Fatal("beneficiary credit not linked to original deposit", line.DepositOrderIdx, q.SolOrderIdx)
	}
	var held, count int
	if err = db.QueryRow("SELECT COUNT(*) FROM account_hold WHERE status='held'").Scan(&held); err != nil || held != 0 {
		t.Fatal("fee hold remained", held, err)
	}
	if err = db.QueryRow("SELECT COUNT(*) FROM ledger_voucher WHERE action='credit_sol'").Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate receipt", count, err)
	}
	assertLedgerBalanced(t, db)
}

func TestSolCreditReviewMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "credit_review")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, version := range []uint{147, 148, 147, 148} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(version, err)
		}
	}
	mustExec(t, db, `INSERT INTO merchant_sol_evidence_review(attempt_kind,source_id,signature,revision,operator_name,owner_name,missing_evidence,next_check_at)
 VALUES('sol_credit',1,'sig',1,'operator','owner','check amount',UTC_TIMESTAMP(3)+INTERVAL 1 HOUR)`)
	if err = m.Migrate(147); err == nil || !strings.Contains(err.Error(), "ck_exception_evidence_review") {
		t.Fatal("unsafe downgrade", err)
	}
	if ledgerCount(t, db, "merchant_sol_evidence_review") != 1 {
		t.Fatal("lost handoff")
	}
}
