//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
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
	readCredit := func(scope string) bo.ChainUSDLine {
		t.Helper()
		report, e := s.AdminChainUSD(ctx, admin, scope, 1)
		if e != nil || report.Count != 1 || report.Deposits != 1 || report.Payments != 0 || len(report.Items) != 1 {
			t.Fatal("deposit report", e, report)
		}
		return report.Items[0]
	}
	if l := readCredit(bo.ReceiptIssues); !slices.Contains(l.Issues, bo.CreditMissing) || l.ExpectedUSD != "0.97" || l.PostedUSD != "" || l.UserIdx != userIdx {
		t.Fatal("unposted beneficiary credit", l)
	}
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
	if l := readCredit(bo.ChainUSDDeposit); len(l.Issues) != 0 || l.Transaction != signature || l.VoucherIdx != result.VoucherIdx || l.LinkedVoucherIdx != l.VoucherIdx || l.PostedUSD != "0.97" || l.RecordedUSD != l.ExpectedUSD {
		t.Fatal("settled beneficiary credit", l)
	}
	mustExec(t, db, `INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
     VALUES('solana-devnet',?,990,?,'10000',REPEAT('a',64),'{}')`, signature, q.FeePayer)
	atoms := decimal.RequireFromString(q.PayQuantity).Shift(9).String()
	mustExec(t, db, `INSERT INTO chain_transfer_event(transaction_id,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
      SELECT id,0,?,'system','',9,?,?,?,?,? FROM chain_observed_transaction WHERE signature=?`, q.AssetID, wallet, wallet, collector, collector, atoms, signature)
	if l := readCredit(bo.ReconcileAll); !l.Observed || len(l.Issues) != 0 {
		t.Fatal("matching listener receipt", l)
	}
	mustExec(t, db, "UPDATE chain_transfer_event SET amount_atoms='1'")
	if l := readCredit(bo.ReceiptIssues); !slices.Contains(l.Issues, bo.CreditReceiptMismatch) {
		t.Fatal("wrong observed amount", l)
	}
	mustExec(t, db, "UPDATE chain_transfer_event SET amount_atoms=?", atoms)
	mustExec(t, db, "UPDATE sol_deposit_order SET credited_usd=0.95")
	if l := readCredit(bo.ReceiptIssues); !slices.Contains(l.Issues, bo.CreditWrongAmount) || l.ExpectedUSD != "0.97" || l.RecordedUSD != "0.95" || l.PostedUSD != "0.97" {
		t.Fatal("independent amounts", l)
	}
	mustExec(t, db, "UPDATE sol_deposit_order SET credited_usd=0.97")
	mustExec(t, db, `UPDATE ledger_entry e JOIN sol_deposit_order o ON o.credit_voucher_id=e.voucher_id
      JOIN user_account a ON a.user_id=1 AND a.kind='usd_balance' SET e.account_id=a.id WHERE e.side='credit'`)
	if l := readCredit(bo.ReceiptIssues); !slices.Contains(l.Issues, bo.CreditWrongEntries) {
		t.Fatal("wrong payee", l)
	}
	mustExec(t, db, `UPDATE ledger_entry e JOIN sol_deposit_order o ON o.credit_voucher_id=e.voucher_id
      JOIN user_account a ON a.user_id=2 AND a.kind='usd_balance' SET e.account_id=a.id,e.amount=0.47 WHERE e.side='credit'`)
	mustExec(t, db, `INSERT INTO ledger_entry(voucher_id,line_no,account_id,unit,side,amount,balance_after,balance_part)
      SELECT e.voucher_id,3,e.account_id,e.unit,e.side,0.50,e.balance_after,e.balance_part FROM ledger_entry e
      JOIN sol_deposit_order o ON o.credit_voucher_id=e.voucher_id WHERE e.side='credit'`)
	if l := readCredit(bo.ReceiptIssues); !slices.Contains(l.Issues, bo.CreditDuplicate) || l.PostedUSD != "0.97" {
		t.Fatal("duplicate credit hidden by total", l)
	}
	mustExec(t, db, "UPDATE ledger_voucher SET business_id=2 WHERE action='credit_sol'")
	report, e := s.AdminChainUSD(ctx, admin, bo.ReceiptIssues, 1)
	if e != nil || report.Count != 2 || len(report.Items) != 2 || !slices.Contains(report.Items[0].Issues, bo.CreditWrongLink) ||
		!slices.Contains(report.Items[1].Issues, bo.CreditOrphan) || report.Items[1].VoucherIdx != result.VoucherIdx {
		t.Fatal("orphaned credit", report, e)
	}
	ledgerBalance(t, ledger, 2, "0.97")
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
