//go:build integration

package server

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"sync/atomic"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/0xabcd-k/DexWallet/backend/session"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/mr-tron/base58"
)

func checkCombinedReservations(t *testing.T, s *shared.ServiceContext, call orderHTTPCall, wallet, share, otherToken string, otherID int64, fee *atomic.Uint64, privateKey ed25519.PrivateKey) {
	t.Helper()
	ctx := context.Background()
	const prefix = "/v1/user/merchant-checkout/"
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Use separate payer accounts so posted vouchers remain available to the audit checks.
	type payer struct {
		actor user.Actor
		token string
	}
	fresh := func(email string) payer {
		t.Helper()
		u, err := s.Users.ResolveOrCreateVerifiedEmail(ctx, normalizedEmail(t, email))
		if err != nil {
			t.Fatal(err)
		}
		a := user.Actor{UserID: u.User.Id, AuthVersion: u.User.AuthVersion}
		token, _, err := s.Tokens.IssueForClient(a.UserID, a.AuthVersion, session.TestAppClient)
		if err != nil {
			t.Fatal(err)
		}
		if err = testRun.Record("redis", s.RedisKey("user", fmt.Sprint(a.UserID))); err != nil {
			t.Fatal(err)
		}
		exec("INSERT INTO user_account(user_id,kind,balance) VALUES(?,'usd_balance',3.02)", a.UserID)
		return payer{a, token}
	}
	a, b := fresh("combined-sol-a@example.com"), fresh("combined-sol-b@example.com")
	offer := func(token string) types.MerchantCombinedSolPreviewData {
		t.Helper()
		_, raw := call("POST", prefix+"preview-combined-sol", token, types.MerchantCombinedSolPreviewRequest{ShareToken: share, WalletAddress: wallet, BalanceUsd: "3.00", IncludeOffer: true}, 200, "OK")
		var q types.MerchantCombinedSolPreviewData
		if err := json.Unmarshal(raw, &q); err != nil || q.QuoteIdx == "" {
			t.Fatal(q, err)
		}
		return q
	}
	consent := func(q types.MerchantCombinedSolPreviewData) types.MerchantCombinedSolReserveRequest {
		return types.MerchantCombinedSolReserveRequest{QuoteIdx: q.QuoteIdx, ShareToken: share, BalanceUsd: q.BalanceUsd, FailureFeeCapUsd: q.FailureFeeCapUsd}
	}
	funds := func(id int64, available, held string) {
		t.Helper()
		var matches bool
		if err := s.DB.QueryRow("SELECT balance=? AND held_balance=? FROM user_account WHERE user_id=? AND kind='usd_balance'", available, held, id).Scan(&matches); err != nil || !matches {
			t.Fatal("account differs", id, available, held, err)
		}
	}
	checkDaily := func(token, want string) {
		t.Helper()
		_, raw := call("GET", "/v1/user/transfer-policy", token, nil, 200, "OK")
		var policy types.TransferPolicyData
		if err := json.Unmarshal(raw, &policy); err != nil || policy.UsedToday != want {
			t.Fatal("daily amount", policy.UsedToday, want, err)
		}
	}
	merchantLedger := func() (v string) {
		t.Helper()
		if err := s.DB.QueryRow("SELECT COALESCE(SUM(balance_usd),0) FROM merchant_payable").Scan(&v); err != nil {
			t.Fatal(err)
		}
		return
	}
	beforeLedger := merchantLedger()
	qa, qb := offer(a.token), offer(b.token)
	bad := consent(qa)
	bad.FailureFeeCapUsd = "0.00"
	call("POST", prefix+"reserve-combined-sol", a.token, bad, 409, "CONFLICT")
	call("POST", prefix+"reserve-combined-sol", b.token, consent(qa), 404, "NOT_FOUND")
	fee.Store(11000)
	call("POST", prefix+"reserve-combined-sol", a.token, consent(qa), 409, "CONFLICT")
	fee.Store(10000)
	exec("UPDATE user_account SET balance=3 WHERE user_id=? AND kind='usd_balance'", a.actor.UserID)
	call("POST", prefix+"reserve-combined-sol", a.token, consent(qa), 422, "INSUFFICIENT_BALANCE")
	funds(a.actor.UserID, "3.00", "0")
	var n int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM account_hold WHERE business_type IN ('combined_sol_principal','combined_sol_failure')").Scan(&n); err != nil || n != 0 {
		t.Fatal("partial hold", n, err)
	}
	exec("UPDATE user_account SET balance=3.02 WHERE user_id=? AND kind='usd_balance'", a.actor.UserID)
	type result struct {
		payer payer
		q     types.MerchantCombinedSolPreviewData
		err   error
	}
	start := make(chan struct{})
	done := make(chan result, 2)
	for _, r := range []result{{a, qa, nil}, {b, qb, nil}} {
		go func(r result) {
			<-start
			_, r.err = s.Backoffice.ReserveCombinedSolana(ctx, s.ChainAssets, r.payer.actor, share, r.q.QuoteIdx, r.q.BalanceUsd, r.q.FailureFeeCapUsd, chainassets.SolanaDevnetSOL)
			done <- r
		}(r)
	}
	close(start)
	winner, loser := <-done, <-done
	if winner.err != nil {
		winner, loser = loser, winner
	}
	var issue *apperror.Error
	if winner.err != nil || !errors.As(loser.err, &issue) || issue.Code != apperror.Conflict {
		t.Fatal("competing confirmations", winner.err, loser.err)
	}
	// Recover the same winning attempt after a lost response without querying the chain again.
	fee.Store(11000)
	_, raw := call("POST", prefix+"reserve-combined-sol", winner.payer.token, consent(winner.q), 200, "OK")
	var receipt types.MerchantCombinedSolReservationData
	if err := json.Unmarshal(raw, &receipt); err != nil || receipt.State != "reserved_unsigned" || receipt.TotalSol != "0.00351" {
		t.Fatal(receipt, err)
	}
	funds(winner.payer.actor.UserID, "0", "3.02")
	funds(loser.payer.actor.UserID, "3.02", "0")
	checkout := func(token string) types.MerchantCheckoutData {
		t.Helper()
		_, raw := call("POST", "/v1/user/merchant-checkout", token, map[string]string{"code": share}, 200, "OK")
		var data types.MerchantCheckoutData
		if err := json.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	checkDaily(winner.payer.token, "10.00")
	checkDaily(loser.payer.token, "0.00")
	recovered := checkout(winner.payer.token)
	if recovered.State != "processing" || recovered.CombinedSolReservedQuoteIdx != winner.q.QuoteIdx || recovered.CombinedSolReservedBalanceUsd != "3.00" || recovered.CombinedSolReservedFailureUsd != "0.02" || recovered.CombinedSolReservedWallet != wallet || recovered.PaymentIdx != "" || recovered.BalancePaymentAvailable {
		t.Fatal("recovery", recovered)
	}
	if outsider := checkout(otherToken); outsider.CombinedSolReservedQuoteIdx != "" || outsider.CombinedSolReservedWallet != "" {
		t.Fatal("exposed another payer", outsider)
	}
	call("POST", prefix+"pay-balance", loser.payer.token, map[string]string{"shareToken": share, "orderIdx": recovered.Idx, "amountUsd": "10.00"}, 409, "CONFLICT")
	release := types.MerchantCombinedSolReleaseRequest{ShareToken: share, QuoteIdx: winner.q.QuoteIdx}
	call("POST", prefix+"release-combined-sol", otherToken, release, 404, "NOT_FOUND")
	for range 2 {
		call("POST", prefix+"release-combined-sol", winner.payer.token, release, 200, "OK")
	}
	funds(winner.payer.actor.UserID, "3.02", "0")
	if row := checkout(winner.payer.token); row.State != "open" || row.CombinedSolReservedQuoteIdx != "" {
		t.Fatal("cancelled", row)
	}
	// Released offers cannot be revived, and a sub-cent failure cap creates only a principal hold.
	call("POST", prefix+"reserve-combined-sol", winner.payer.token, consent(winner.q), 200, "OK")
	funds(winner.payer.actor.UserID, "3.02", "0")
	fee.Store(1)
	zero := offer(a.token)
	again := make(chan error, 2)
	ready := make(chan struct{})
	for range 2 {
		go func() {
			<-ready
			r, err := s.Backoffice.ReserveCombinedSolana(ctx, s.ChainAssets, a.actor, share, zero.QuoteIdx, zero.BalanceUsd, zero.FailureFeeCapUsd, chainassets.SolanaDevnetSOL)
			if err == nil && (r.State != "reserved_unsigned" || r.QuoteIdx != zero.QuoteIdx) {
				err = fmt.Errorf("unexpected retry receipt: %+v", r)
			}
			again <- err
		}()
	}
	close(ready)
	for range 2 {
		if err := <-again; err != nil {
			t.Fatal(err)
		}
	}
	funds(a.actor.UserID, "0.02", "3")
	centralToken, _, issueErr := s.Tokens.Issue(a.actor.UserID, a.actor.AuthVersion)
	if issueErr != nil {
		t.Fatal(issueErr)
	}
	if central := businessHistory(t, call, centralToken, "payments"); len(central.Items) != 0 {
		t.Fatal("non-App session exposed an unsigned chain payment", central)
	}
	reservations := businessHistory(t, call, a.token, "payments&status=processing")
	if len(reservations.Items) != 1 || reservations.Items[0].MerchantOrderToken != share || reservations.Items[0].AssetId != "solana-devnet:sol" {
		t.Fatal("missing active reservation", reservations)
	}
	if foreign := businessHistory(t, call, b.token, "payments&businessIdx="+reservations.Items[0].BusinessIdx); len(foreign.Items) != 0 {
		t.Fatal("another payer gained reservation", foreign)
	}
	var zeroHold bool
	if err := s.DB.QueryRow("SELECT failure_hold_id IS NULL FROM merchant_combined_sol_quote WHERE quote_idx=?", zero.QuoteIdx).Scan(&zeroHold); err != nil || !zeroHold {
		t.Fatal("zero fee", err)
	}
	exec("UPDATE merchant_combined_sol_quote SET reserved_at=UTC_TIMESTAMP(3)-INTERVAL 2 SECOND,expires_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND WHERE quote_idx=?", zero.QuoteIdx)
	for _, want := range []bool{true, false} {
		worked, err := s.Backoffice.ExpireUnsignedCombinedSol(ctx)
		if err != nil || worked != want {
			t.Fatal("expiry", worked, err)
		}
	}
	funds(a.actor.UserID, "3.02", "0")
	if row := checkout(a.token); row.State != "open" || row.PaymentIdx != "" {
		t.Fatal("expiry changed payment", row)
	}
	if released := businessHistory(t, call, a.token, "payments&status=processing"); len(released.Items) != 0 {
		t.Fatal("released reservation still listed", released)
	}
	funds(otherID, "3.00", "0")
	checkDaily(winner.payer.token, "0.00")
	if merchantLedger() != beforeLedger {
		t.Fatal("unsigned reservation changed merchant payable")
	}
	fee.Store(10000)
	checkCombinedUSDCReservations(t, s, call, wallet, share, a.token, b.token, a.actor.UserID, fee)
	checkCombinedTestUSDT(t, s, call, share, fresh("combined-test-usdt@example.com").token, privateKey)
	checkDaily(a.token, "0.00")
	if merchantLedger() != beforeLedger {
		t.Fatal("unsigned USDC reservation changed merchant payable")
	}
	for _, race := range []bool{false, true} {
		p := fresh(fmt.Sprintf("combined-usdc-sign-%t@example.com", race))
		checkCombinedUSDCSigning(t, s, call, share, p.token, b.token, p.actor, privateKey, fee, race)
	}
	// Exercise the real App routes, then race another payer's cancellation and
	// signature on an independent order with the same fixture wallet.
	fee.Store(10000)
	terms := offer(a.token)
	prepare := func(p payer, idx string) types.MerchantSolQuoteData {
		t.Helper()
		_, data := call("POST", prefix+"prepare-combined-sol-signing", p.token, types.MerchantCombinedSolSigningRequest{ShareToken: share, QuoteIdx: idx}, 200, "OK")
		var original types.MerchantSolQuoteData
		if err := json.Unmarshal(data, &original); err != nil || original.QuoteIdx != idx || original.WalletAddress != wallet || original.AmountUsd != "7.00" || original.TotalSol != "0.00351" {
			t.Fatal("signing payload", original, err)
		}
		return original
	}
	sign := func(q types.MerchantSolQuoteData) string {
		t.Helper()
		msg, e := base64.StdEncoding.DecodeString(q.MessageBase64)
		if e != nil {
			t.Fatal(e)
		}
		return base58.Encode(ed25519.Sign(privateKey, msg))
	}
	call("POST", prefix+"reserve-combined-sol", a.token, consent(terms), 200, "OK")
	original := prepare(a, terms.QuoteIdx)
	req := types.AuthorizeMerchantSolRequest{QuoteIdx: original.QuoteIdx, ShareToken: share, UserSignature: sign(original), SolFailureFeeCapUsd: terms.FailureFeeCapUsd}
	call("POST", prefix+"authorize-combined-sol", b.token, req, 404, "NOT_FOUND")
	// A reservation alone is not a signed payment. Recheck on authorization,
	// while a submitted signature can still be replayed after a restriction.
	exec("UPDATE user SET transaction_restrictions=? WHERE id=?", user.MerchantPayment, a.actor.UserID)
	call("POST", prefix+"authorize-combined-sol", a.token, req, 423, "TRANSACTION_RESTRICTED")
	exec("UPDATE user SET transaction_restrictions=0 WHERE id=?", a.actor.UserID)
	call("POST", prefix+"authorize-combined-sol", a.token, req, 200, "OK")
	exec("UPDATE user SET transaction_restrictions=? WHERE id=?", user.MerchantPayment, a.actor.UserID)
	call("POST", prefix+"authorize-combined-sol", a.token, req, 200, "OK")
	exec("UPDATE user SET transaction_restrictions=0 WHERE id=?", a.actor.UserID)
	signed := checkout(a.token)
	if signed.CombinedSolState != "accepted" || signed.SolAttemptStatus != "waiting" || signed.State != "processing" {
		t.Fatal("missing accepted original", signed)
	}
	if central := businessHistory(t, call, centralToken, "payments"); len(central.Items) != 0 {
		t.Fatal("non-App session exposed an accepted chain payment", central)
	}
	payments := businessHistory(t, call, a.token, "payments&status=processing")
	if len(payments.Items) != 1 || payments.Items[0].MerchantOrderToken != share {
		t.Fatal("accepted payment must appear once", payments)
	}
	page := businessHistory(t, call, a.token, "chain&status=processing")
	if len(page.Items) != 1 || page.Items[0].BusinessType != "payment" || page.Items[0].MerchantOrderToken != share ||
		page.Items[0].AmountUsd != signed.AmountUsd || page.Items[0].AssetId != "solana-devnet:sol" {
		t.Fatal("expected one full merchant order, not a separate deposit", page)
	}
	if other := businessHistory(t, call, b.token, "chain&businessIdx="+page.Items[0].BusinessIdx); len(other.Items) != 0 {
		t.Fatal("another wallet gained the signed checkout", other)
	}
	call("POST", prefix+"release-combined-sol", a.token, types.MerchantCombinedSolReleaseRequest{ShareToken: share, QuoteIdx: req.QuoteIdx}, 409, "CONFLICT")
	funds(a.actor.UserID, "0", "3.02")
	previous := share
	// One release, two late transfers. This is a read fixture, not a
	// payout simulation. The current attempt on the order must be unaffected.
	const incoming = "late-sol-history"
	exec(`INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
        VALUES(?,?,1,?,'10',REPEAT('a',64),'{}')`, chainassets.SolanaDevnet, incoming, wallet)
	for ix := range 2 {
		exec(`INSERT INTO chain_transfer_event(transaction_id,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
            SELECT id,?,?,'system','',9,fee_payer,fee_payer,'collector','collector','500000'
            FROM chain_observed_transaction WHERE signature=?`, ix, chainassets.SolanaDevnetSOL, incoming)
	}
	exec(`INSERT INTO merchant_combined_sol_return(event_id,attempt_id,eligibility)
        SELECT e.id,q.id,'verified'
        FROM chain_transfer_event e JOIN chain_observed_transaction tx ON tx.id=e.transaction_id
        JOIN merchant_combined_sol_quote q ON q.quote_idx=? WHERE tx.signature=?`, winner.q.QuoteIdx, incoming)
	settle := func(instruction int) {
		exec(`INSERT INTO solana_payout(request_key,sender,recipient,lamports,blockhash,last_valid_height,message_hash,signature,state,recovery_state)
            VALUES(?,'collector',?,500000,'test',500,SHA2(?,256),REPEAT(?,64),'confirmed','confirmed')`,
			fmt.Sprintf("sol-history-%d", instruction), wallet, fmt.Sprintf("history-message-%d", instruction), instruction+1)
		exec(`UPDATE merchant_combined_sol_return r JOIN merchant_combined_sol_quote q ON q.id=r.attempt_id
            JOIN chain_transfer_event e ON e.id=r.event_id JOIN solana_payout p ON p.request_key=?
            SET r.responsibility='platform',r.reviewed_by='test',r.review_reason='fixture',r.reviewed_at=UTC_TIMESTAMP(3),
                r.payout_id=p.id,r.returned_at=UTC_TIMESTAMP(3),r.paid_fee_lamports=5000,r.charged_usd=0
            WHERE q.quote_idx=? AND e.instruction_index=?`, fmt.Sprintf("sol-history-%d", instruction), winner.q.QuoteIdx, instruction)
	}
	settle(0)
	checkReturnHistory(t, call, winner.payer.token, otherToken, previous, "3.00", 1, 1)
	settle(1)
	checkReturnHistory(t, call, winner.payer.token, otherToken, previous, "3.00", 0, 2)
	if row := checkout(a.token); row.State != "processing" || row.SolAttemptStatus != "waiting" {
		t.Fatal("independent return changed the new attempt")
	}
	share = "11777777777777777777777777777777"
	exec(`INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
    SELECT merchant_id,'combined-sol-race',merchant_name,title,amount_usd,valid_minutes,methods,?,pay_url,'open',UTC_TIMESTAMP(3)+INTERVAL 2 MINUTE FROM merchant_order WHERE share_token=?`, share, previous)
	contender := offer(b.token)
	call("POST", prefix+"reserve-combined-sol", b.token, consent(contender), 200, "OK")
	signature := sign(prepare(b, contender.QuoteIdx))
	signing, cancelling := make(chan error, 1), make(chan error, 1)
	gate := make(chan struct{})
	go func() {
		<-gate
		_, err := s.Backoffice.AuthorizeCombinedSolana(ctx, s.ChainAssets, b.actor, share, contender.QuoteIdx, signature, contender.FailureFeeCapUsd, chainassets.SolanaDevnetSOL)
		signing <- err
	}()
	go func() {
		<-gate
		_, err := s.Backoffice.ReleaseCombinedSolana(ctx, b.actor, share, contender.QuoteIdx, chainassets.SolanaDevnetSOL)
		cancelling <- err
	}()
	close(gate)
	signErr, cancelErr := <-signing, <-cancelling
	if (signErr == nil) == (cancelErr == nil) {
		t.Fatal("cancel and signature must be mutually exclusive", signErr, cancelErr)
	}
	var executions int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM sol_deposit_order WHERE quote_idx=?", contender.QuoteIdx).Scan(&executions); err != nil {
		t.Fatal(err)
	}
	if signErr == nil {
		funds(b.actor.UserID, "0", "3.02")
		if executions != 1 {
			t.Fatal("lost accepted execution")
		}
	} else {
		funds(b.actor.UserID, "3.02", "0")
		if executions != 0 {
			t.Fatal("released executable signature")
		}
	}
}
