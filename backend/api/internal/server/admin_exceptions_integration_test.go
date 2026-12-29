//go:build integration

package server

import (
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/mr-tron/base58"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

func checkExceptionHTTP(t *testing.T, db *sql.DB, admin, user string, userID int64, userIdx string, svc *shared.ServiceContext, origin *string, call orderHTTPCall) {
	t.Helper()
	const path = "/v1/admin/exceptions"
	const treasury = "/v1/admin/reconciliation/treasury?network="
	call("GET", treasury+"solana-devnet", user, nil, 401, "UNAUTHENTICATED")
	call("GET", treasury+"solana-mainnet", admin, nil, 400, "INVALID_ARGUMENT")
	call("GET", treasury+"base-sepolia&page=0", admin, nil, 400, "INVALID_ARGUMENT")
	for _, network := range []string{"solana-devnet", "base-sepolia", "tron-nile", "ton-testnet"} {
		_, raw := call("GET", treasury+network, admin, nil, 200, "OK")
		var r types.AdminTreasuryData
		if err := json.Unmarshal(raw, &r); err != nil || r.Network != network || r.AsOf <= 0 || r.EndpointConfigured || len(r.Assets) == 0 || r.Wallets == nil {
			t.Fatal("treasury report", err, string(raw))
		}
		for _, a := range r.Assets {
			if a.PayoutBalance != "" || a.Headroom != "" || len(a.Issues) == 0 {
				t.Fatal("unknown treasury reported as funded", a)
			}
		}
	}
	const moves = "/v1/admin/reconciliation/treasury/moves"
	call("GET", moves, user, nil, 401, "UNAUTHENTICATED")
	call("GET", moves+"?scope=broken", admin, nil, 400, "INVALID_ARGUMENT")
	call("POST", moves, admin, types.ApplyTreasuryMoveRequest{RequestKey: strings.Repeat("a", 64), Purpose: "sweep", Sender: "outside", Recipient: "unconfigured", AssetId: chainassets.SolanaDevnetSOL, Quantity: "1", Reason: "route"}, 400, "INVALID_ARGUMENT")
	if _, err := db.Exec(`INSERT INTO treasury_move(applicant_id,request_key,network,purpose,sender,recipient,asset_id,amount_atoms,fee_lamports,funding_lamports,reason,state,active_sender)
        VALUES(999,REPEAT('b',64),'solana-devnet','sweep','source','target','solana-devnet:sol','9007199254740993',5000,0,'test','pending','source')`); err != nil {
		t.Fatal(err)
	}
	_, moveRaw := call("GET", moves, admin, nil, 200, "OK")
	var list types.AdminTreasuryMovesData
	if err := json.Unmarshal(moveRaw, &list); err != nil || !list.Enabled || len(list.Items) != 1 || !list.Items[0].CanReview || list.Items[0].CanCancel || list.Items[0].Quantity != "9007199.254740993" || list.Items[0].FeeSol != "0.000005" || list.Items[0].ApplicantIdx == "999" || strings.Contains(string(moveRaw), "requestKey") {
		t.Fatal("internal transfer", string(moveRaw), err)
	}
	reviewMove := moves + "/" + list.Items[0].Idx + "/review"
	decision := map[string]string{"decision": "reject", "expectedState": "pending", "reason": "incorrect route"}
	call("POST", reviewMove, user, decision, 401, "UNAUTHENTICATED")
	_, moveRaw = call("POST", reviewMove, admin, decision, 200, "OK")
	var rejected types.TreasuryMove
	if err := json.Unmarshal(moveRaw, &rejected); err != nil || rejected.State != "rejected" || rejected.ReviewerIdx == "" || rejected.ReviewedAt <= 0 || rejected.CanReview {
		t.Fatal("rejected transfer", string(moveRaw), err)
	}
	if _, err := db.Exec(`INSERT INTO treasury_move(applicant_id,request_key,network,purpose,sender,recipient,asset_id,amount_atoms,fee_lamports,funding_lamports,reason,state,active_sender,reviewer_id,review_reason,reviewed_at,payout_id,payout_signature)
        VALUES(999,REPEAT('c',64),'solana-devnet','rebalance','source','target','solana-devnet:sol','100000',5000,0,'test','sending','source',998,'ok',UTC_TIMESTAMP(6),80,'signed-devnet')`); err != nil {
		t.Fatal(err)
	}
	_, moveRaw = call("GET", moves, admin, nil, 200, "OK")
	if err := json.Unmarshal(moveRaw, &list); err != nil || len(list.Items) != 1 || list.Items[0].Signature != "signed-devnet" || list.Items[0].ActualFeeSol != "" || list.Items[0].CanReview || list.Items[0].CanCancel {
		t.Fatal("in-flight cost or actions", string(moveRaw), err)
	}
	if _, err := db.Exec(`UPDATE treasury_move SET state='failed',active_sender=NULL,finished_at=UTC_TIMESTAMP(6),actual_fee_lamports=5000,failure_evidence='internal-proof' WHERE payout_id=80`); err != nil {
		t.Fatal(err)
	}
	_, moveRaw = call("GET", moves+"?scope=all", admin, nil, 200, "OK")
	if err := json.Unmarshal(moveRaw, &list); err != nil || len(list.Items) != 2 || list.Items[0].State != "failed" || list.Items[0].ActualFeeSol != "0.000005" || list.Items[0].FundedSol != "0" || list.Items[0].FinishedAt <= 0 || strings.Contains(string(moveRaw), "internal-proof") {
		t.Fatal("failed move", string(moveRaw), err)
	}
	call("GET", moves+"?network=base-mainnet", admin, nil, 400, "INVALID_ARGUMENT")
	if _, err := db.Exec(`INSERT INTO treasury_move(applicant_id,request_key,network,purpose,sender,recipient,asset_id,amount_atoms,fee_lamports,funding_lamports,reason,state,reviewer_id,review_reason,reviewed_at,base_payout_id,payout_signature,fee_wei,actual_fee_wei,finished_at)
        VALUES(999,REPEAT('d',64),'base-sepolia','sweep','source','target','base-sepolia:eth','100000000000000000001',0,0,'test','delivered',998,'ok',UTC_TIMESTAMP(6),80,'base-hash','123456789123','123456789012',UTC_TIMESTAMP(6))`); err != nil {
		t.Fatal(err)
	}
	_, moveRaw = call("GET", moves+"?network=base-sepolia&scope=all", admin, nil, 200, "OK")
	var baseList types.AdminTreasuryMovesData
	if err := json.Unmarshal(moveRaw, &baseList); err != nil || len(baseList.Items) != 1 || baseList.Items[0].Signature != "base-hash" || baseList.Items[0].Quantity != "100.000000000000000001" || baseList.Items[0].FeeEth != "0.000000123456789123" || baseList.Items[0].ActualFeeEth != "0.000000123456789012" || baseList.Items[0].ActualFeeSol != "" || baseList.Items[0].CanCancel {
		t.Fatal("Base network filter or units", string(moveRaw), err)
	}
	if _, err := db.Exec(`INSERT INTO treasury_move(applicant_id,request_key,network,purpose,sender,recipient,asset_id,amount_atoms,fee_lamports,funding_lamports,reason,state,active_sender,reviewer_id,review_reason,reviewed_at,tron_payout_id,payout_signature,fee_cap_sun,estimated_fee_sun)
 VALUES(999,REPEAT('e',64),'tron-nile','rebalance','source','target','tron-nile:trx','100001',0,0,'test','sending','source',998,'ok',UTC_TIMESTAMP(6),80,'nile-id',267000,0)`); err != nil {
		t.Fatal(err)
	}
	_, moveRaw = call("GET", moves+"?network=tron-nile&scope=active", admin, nil, 200, "OK")
	var nileList types.AdminTreasuryMovesData
	if err := json.Unmarshal(moveRaw, &nileList); err != nil || len(nileList.Items) != 1 || nileList.Items[0].FeeCapTrx != "0.267" || nileList.Items[0].EstimatedFeeTrx != "0" || nileList.Items[0].ActualFeeTrx != "" || nileList.Items[0].Quantity != "0.100001" || nileList.Items[0].FeeSol != "" {
		t.Fatal("pending Nile cost", string(moveRaw), err)
	}
	if _, err := db.Exec(`UPDATE treasury_move SET state='delivered',active_sender=NULL,finished_at=UTC_TIMESTAMP(6),actual_fee_sun=0 WHERE tron_payout_id=80`); err != nil {
		t.Fatal(err)
	}
	_, moveRaw = call("GET", moves+"?network=tron-nile&scope=all", admin, nil, 200, "OK")
	if err := json.Unmarshal(moveRaw, &nileList); err != nil || len(nileList.Items) != 1 || nileList.Items[0].ActualFeeTrx != "0" || nileList.Items[0].Signature != "nile-id" {
		t.Fatal("solid zero burn", string(moveRaw), err)
	}
	if _, err := db.Exec(`INSERT INTO treasury_move(applicant_id,request_key,network,purpose,sender,recipient,asset_id,amount_atoms,fee_lamports,funding_lamports,reason,state,reviewer_id,review_reason,reviewed_at,ton_intent_id,payout_signature,fee_cap_nano,estimated_fee_nano,estimated_gain_nano,actual_gain_nano,actual_fee_nano,storage_nano,finished_at)
 VALUES(999,REPEAT('f',64),'ton-testnet','rebalance','source','target','ton-testnet:ton','10000000',0,0,'test','delivered',998,'ok',UTC_TIMESTAMP(6),80,'ton-body',1000000,387834,9963000,9963591,387735,8,UTC_TIMESTAMP(6))`); err != nil {
		t.Fatal(err)
	}
	_, moveRaw = call("GET", moves+"?network=ton-testnet&scope=all", admin, nil, 200, "OK")
	var tonList types.AdminTreasuryMovesData
	if err := json.Unmarshal(moveRaw, &tonList); err != nil || len(tonList.Items) != 1 {
		t.Fatal("TON filter", string(moveRaw), err)
	}
	item := tonList.Items[0]
	if item.Quantity != "0.01" || item.EstimatedGainTon != "0.009963" || item.ActualGainTon != "0.009963591" || item.FeeCapTon != "0.001" || item.ActualFeeTon != "0.000387735" || item.StorageTon != "0.000000008" || item.FundedTon != "" || item.FeeSol != "" || item.Signature != "ton-body" {
		t.Fatal("TON amounts", string(moveRaw))
	}
	const credits = "/v1/admin/reconciliation/chain-usd"
	call("GET", credits, user, nil, 401, "UNAUTHENTICATED")
	call("GET", credits+"?scope=apply", admin, nil, 400, "INVALID_ARGUMENT")
	call("GET", credits+"?page=0", admin, nil, 400, "INVALID_ARGUMENT")
	_, body := call("GET", credits+"?page=9999", admin, nil, 200, "OK")
	var creditReport types.AdminChainUsdData
	if err := json.Unmarshal(body, &creditReport); err != nil || creditReport.AsOf <= 0 || creditReport.Items == nil || len(creditReport.Items) != 0 || creditReport.HasMore {
		t.Fatal("invalid credit report", err, string(body))
	}
	const ledgerPath = "/v1/admin/reconciliation/receipts"
	call("GET", ledgerPath, user, nil, 401, "UNAUTHENTICATED")
	call("GET", ledgerPath+"?scope=apply", admin, nil, 400, "INVALID_ARGUMENT")
	call("GET", ledgerPath+"?page=0", admin, nil, 400, "INVALID_ARGUMENT")
	call("GET", path+"?eventIdx=bad", admin, nil, 400, "INVALID_ARGUMENT")
	call("GET", path, user, nil, 401, "UNAUTHENTICATED")
	page := func(query string) types.AdminExceptionsData {
		t.Helper()
		_, raw := call("GET", path+query, admin, nil, 200, "OK")
		var data types.AdminExceptionsData
		if err := json.Unmarshal(raw, &data); err != nil || data.Items == nil || data.AsOf <= 0 || strings.Contains(string(raw), "internal-only") {
			t.Fatal("invalid exception response", err, string(raw))
		}
		return data
	}
	read := func(query string) []types.AdminExceptionItem { return page(query).Items }
	balance := func(query string, want string, count int64) {
		t.Helper()
		for _, b := range page(query).Liabilities {
			if b.AssetId == "solana-devnet:sol" && b.Network == "solana-devnet" && b.Quantity == want && b.EventCount == count {
				return
			}
		}
		t.Fatalf("expected %s SOL from %d receipts", want, count)
	}
	exec := func(query string, args ...any) int64 {
		t.Helper()
		result, err := db.Exec(query, args...)
		if err != nil {
			t.Fatal(err)
		}
		id, err := result.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	read("?scope=payout")
	addr := exec("INSERT INTO chain_receive_address(network,owner,route) VALUES('solana-devnet','case-wallet','single_use')")
	exec("INSERT INTO chain_receive_address(network,owner,route) VALUES('solana-devnet','no-terms','single_use')")
	exec(`INSERT INTO chain_receive_request(request_key,address_id,payment_reference,purpose,beneficiary_id,payer_owner,asset_id,amount_atoms,opens_at,expires_at)
        VALUES('internal-only',?,'','deposit',?,'sender','solana-devnet:sol','9007199254740993',100,200)`, addr, userID)
	signature := base58.Encode([]byte(strings.Repeat("s", 64)))
	tx := exec(`INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
        VALUES('solana-devnet',?,8,'sender','5000',REPEAT('a',64),'{"Transaction":{"blockTime":200},"raw":"internal-only"}')`, signature)
	payer := "sender"
	transfer := func(index int, asset, recipient, atoms string) int64 {
		t.Helper()
		return exec(`INSERT INTO chain_transfer_event(transaction_id,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
            VALUES(?,?,?,'system','',9,'from',?,?,?,?)`, tx, index, asset, payer, recipient, recipient, atoms)
	}
	transfer(0, "solana-devnet:sol", "case-wallet", "9007199254740992")
	transfer(1, "solana-devnet:sol", "case-wallet", "9007199254740994")
	transfer(2, "solana-devnet:sol", "no-terms", "100")
	transfer(3, "solana-devnet:usdc", "case-wallet", "1")
	transfer(4, "solana-devnet:sol", "unregistered", "1")
	get := func(query string) map[int64]types.AdminExceptionItem {
		t.Helper()
		out := map[int64]types.AdminExceptionItem{}
		for _, r := range read(query) {
			if r.Signature == signature {
				out[r.Position] = r
			}
		}
		return out
	}
	rows := get("")
	r := rows[0]
	if len(rows) != 4 || r.Idx == "" || r.Idx == rows[1].Idx || r.UserIdx != userIdx || r.Quantity != "9007199.254740992" || r.ExpectedQuantity != "9007199.254740993" ||
		r.IncludedAt != r.ExpiresAt || !slices.Equal(r.Issues, []string{"underpaid", "late"}) || !slices.Equal(rows[1].Issues, []string{"overpaid", "late"}) ||
		!slices.Equal(rows[2].Issues, []string{"no_request"}) || !slices.Equal(rows[3].Issues, []string{"wrong_asset", "late"}) || rows[3].ExpectedQuantity != "" {
		t.Fatal("receipt evidence", rows)
	}
	if r.CanMatch || r.RequestIdx == "" || r.LiabilityQuantity != r.Quantity || rows[2].RequestIdx != "" {
		t.Fatal("incorrect liability", rows)
	}
	balance("?page=2", "18014398.509482086", 3)
	for _, pos := range []int64{0, 1, 2, 3} {
		call("POST", path+"/"+rows[pos].Idx+"/match", admin, types.MatchReceiptRequest{RequestIdx: r.RequestIdx, Signature: signature, Reason: "check terms"}, 409, "CONFLICT")
	}
	endpoint := path + "/" + r.Idx + "/assign"
	in := types.AssignExceptionRequest{Kind: "receipt", Signature: r.Signature, Owner: "reviewer", MissingEvidence: "verify sender", NextCheckAt: time.Now().Add(time.Hour).UnixMilli()}
	call("POST", endpoint, user, in, 401, "UNAUTHENTICATED")
	expired := in
	expired.NextCheckAt = time.Now().Add(-time.Minute).UnixMilli()
	call("POST", endpoint, admin, expired, 400, "INVALID_ARGUMENT")
	for range 2 {
		call("POST", endpoint, admin, in, 200, "OK")
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action='assign_exception' AND result='success' AND target_realm='receipt_event'").Scan(&count); err != nil || count != 1 {
		t.Fatal("replayed assignment", count, err)
	}
	in.Owner = "other shift"
	call("POST", endpoint, admin, in, 409, "CONFLICT")
	balance("?scope=receipt&dueOnly=true", "18014398.509482086", 3)
	if due := get("?scope=receipt&dueOnly=true"); len(due) != 3 || due[0].Idx != "" {
		t.Fatal("due items", due)
	}
	rows = get("")
	if rows[0].Revision != 1 || rows[0].Operator == "" || rows[0].Owner != "reviewer" || rows[1].Revision != 0 {
		t.Fatal("assignment isolation", rows)
	}
	in.Revision = 1
	in.Signature = "wrong"
	call("POST", endpoint, admin, in, 409, "CONFLICT")
	in.Signature = r.Signature
	call("POST", endpoint, admin, in, 200, "OK")
	// An independently verified event matches the original terms.
	exact := base58.Encode([]byte(strings.Repeat("t", 64)))
	tx = exec(`INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
        VALUES('solana-devnet',?,7,'sender','5000',REPEAT('b',64),'{"Transaction":{"blockTime":100}}')`, exact)
	matched := transfer(0, "solana-devnet:sol", "case-wallet", "9007199254740993")
	var matchedIdx string
	for _, item := range read("") {
		if item.Signature == exact && item.CanMatch && item.RequestIdx == r.RequestIdx && slices.Equal(item.Issues, []string{"unmatched"}) {
			matchedIdx = item.Idx
		}
	}
	if matchedIdx == "" {
		t.Fatal("exact event missing before attribution")
	}
	balance("", "27021597.764223079", 4)
	matchURL := path + "/" + matchedIdx + "/match"
	cmd := types.MatchReceiptRequest{RequestIdx: r.RequestIdx, Signature: exact, Reason: "  "}
	call("POST", matchURL, user, cmd, 401, "UNAUTHENTICATED")
	call("POST", matchURL, admin, cmd, 400, "INVALID_ARGUMENT")
	call("POST", path+"/"+matchedIdx+"/allocate", admin, types.MatchReceiptRequest{RequestIdx: r.RequestIdx, Signature: exact, Reason: "deposit"}, 409, "CONFLICT")
	cmd.Reason = "verified original request"
	cmd.Signature = signature
	call("POST", matchURL, admin, cmd, 409, "CONFLICT")
	cmd.Signature = exact
	in.Signature = exact
	in.Revision = 0
	call("POST", path+"/"+matchedIdx+"/assign", admin, in, 200, "OK")
	call("POST", matchURL, admin, cmd, 409, "CONFLICT")
	cmd.Revision = 1
	for range 2 {
		_, raw := call("POST", matchURL, admin, cmd, 200, "OK")
		var result types.MatchReceiptData
		if e := json.Unmarshal(raw, &result); e != nil || result.EventIdx != matchedIdx || result.RequestIdx != r.RequestIdx {
			t.Fatal("wrong attribution", result, e)
		}
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action='match_receipt' AND result='success' AND target_id=? AND reason=?", matched, cmd.Reason).Scan(&count); err != nil || count != 1 {
		t.Fatal("matching audit", count, err)
	}
	balance("", "18014398.509482086", 3)
	rows = get("")
	if rows[0].MatchedEventIdx != matchedIdx || !slices.Contains(rows[0].Issues, "duplicate") || rows[0].Revision != 2 {
		t.Fatal("matched event not identified", rows)
	}
	in.Signature = exact
	in.Revision = 0
	call("POST", path+"/"+matchedIdx+"/assign", admin, in, 409, "CONFLICT")
	for _, item := range read("") {
		if item.Idx == matchedIdx {
			t.Fatal("resolved event still active")
		}
	}
	// Allocation binds one event only. The original amount remains visible,
	// but the residual is the sole liability for this event.
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	payer = base58.Encode(public)
	const collector = "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5"
	addr = exec("INSERT INTO chain_receive_address(network,owner,route) VALUES('solana-devnet',?,'single_use')", collector)
	exec(`INSERT INTO chain_receive_request(request_key,address_id,payment_reference,purpose,beneficiary_id,payer_owner,asset_id,amount_atoms,opens_at,expires_at)
        VALUES('sale-case',?,'','merchant_payment',1,?,'solana-devnet:sol','10000000000',100,200)`, addr, payer)
	signature = exact
	paid := transfer(1, "solana-devnet:sol", collector, "12000000000")
	transfer(2, "solana-devnet:sol", collector, "11000000000")
	transfer(3, "solana-devnet:sol", collector, "10000000000")
	transfer(4, "solana-devnet:sol", collector, "9000000000")
	rows = get("")
	over := rows[1]
	if !over.CanAllocate || over.CanMatch || over.AllocatedQuantity != "" || over.ExcessQuantity != "2" || over.ExpectedQuantity != "10" || over.LiabilityQuantity != "12" || rows[3].CanAllocate || rows[4].CanAllocate {
		t.Fatal("bad allocation preview", rows)
	}
	cmd = types.MatchReceiptRequest{RequestIdx: over.RequestIdx, Signature: exact, Reason: "verified merchant principal"}
	splitURL := path + "/" + over.Idx + "/allocate"
	call("POST", splitURL, user, cmd, 401, "UNAUTHENTICATED")
	for _, pos := range []int64{3, 4} {
		call("POST", path+"/"+rows[pos].Idx+"/allocate", admin, cmd, 409, "CONFLICT")
	}
	call("POST", path+"/"+over.Idx+"/match", admin, cmd, 409, "CONFLICT")
	call("POST", path+"/"+over.Idx+"/assign", admin, in, 200, "OK")
	call("POST", splitURL, admin, cmd, 409, "CONFLICT")
	cmd.Revision = 1
	balance("", "18014440.509482086", 7)
	for range 2 {
		call("POST", splitURL, admin, cmd, 200, "OK")
	}
	call("POST", path+"/"+over.Idx+"/match", admin, cmd, 409, "CONFLICT")
	cmd.Revision = 0
	call("POST", path+"/"+rows[2].Idx+"/allocate", admin, cmd, 409, "CONFLICT")
	rows = get("")
	rest := rows[1]
	_, rawReceipts := call("GET", ledgerPath+"?scope=pending&page=1", admin, nil, 200, "OK")
	var book types.AdminReceiptReconciliationData
	if err := json.Unmarshal(rawReceipts, &book); err != nil || book.AsOf <= 0 || len(book.Totals) == 0 || strings.Contains(string(rawReceipts), "internal-only") {
		t.Fatal("receipt report", err, string(rawReceipts))
	}
	foundSplit := false
	for _, ev := range book.Items {
		if ev.EventIdx == rest.Idx {
			foundSplit = ev.RequestIdx == rest.RequestIdx && ev.Amounts.ReceivedAtoms == "12000000000" && ev.Amounts.AllocatedAtoms == "10000000000" && ev.Amounts.PendingAtoms == "2000000000" && ev.CanReview && len(ev.Issues) == 0
		}
	}
	if !foundSplit {
		t.Fatal("missing split receipt", book)
	}
	if focus := read("?scope=receipt&eventIdx=" + rest.Idx); len(focus) != 1 || focus[0].Idx != rest.Idx {
		t.Fatal("exception drill-down", focus)
	}
	call("GET", path+"?scope=credit&eventIdx="+rest.Idx, admin, nil, 400, "INVALID_ARGUMENT")
	if rest.Idx != over.Idx || rest.CanAllocate || rest.CanMatch || rest.Quantity != "12" || rest.LiabilityQuantity != "2" || rest.AllocatedQuantity != "10" || rest.ExcessQuantity != "2" ||
		!slices.Equal(rest.Issues, []string{"excess_pending"}) || rest.Owner != in.Owner || rest.Revision != 1 ||
		rows[2].CanAllocate || rows[2].LiabilityQuantity != "11" || rows[2].MatchedEventIdx != over.Idx || !slices.Contains(rows[2].Issues, "duplicate") {
		t.Fatal("split or second transfer misclassified", rows)
	}
	balance("?scope=receipt&dueOnly=true", "18014430.509482086", 7)
	in.Revision = 1
	in.Owner = "return reviewer"
	call("POST", path+"/"+rest.Idx+"/assign", admin, in, 200, "OK")
	if get("")[1].Revision != 2 {
		t.Fatal("surplus cannot be handed off")
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action='allocate_receipt' AND result='success' AND target_id=? AND after_value LIKE '%10000000000 pending 2000000000'", paid).Scan(&count); err != nil || count != 1 {
		t.Fatal("allocation audit", count, err)
	}
	// Responsibility review alone does not transfer funds. It is tied to
	// the same split, signature and latest handoff revision.
	reviewURL := path + "/" + rest.Idx + "/review-return"
	review := types.ReviewSurplusRequest{RequestIdx: rest.RequestIdx, Signature: exact, Revision: 1, Responsibility: "payer", Reason: "verified payment source"}
	if !get("")[1].CanReviewReturn {
		t.Fatal("missing review")
	}
	call("POST", reviewURL, user, review, 401, "UNAUTHENTICATED")
	call("POST", reviewURL, admin, review, 409, "CONFLICT")
	review.Revision = 2
	review.ReturnSignature = "fabricated"
	call("POST", reviewURL, admin, review, 409, "CONFLICT")
	review.ReturnSignature = ""
	review.Signature = "other"
	call("POST", reviewURL, admin, review, 409, "CONFLICT")
	review.Signature = exact
	for range 2 {
		call("POST", reviewURL, admin, review, 200, "OK")
	}
	review.Responsibility = "platform"
	call("POST", reviewURL, admin, review, 409, "CONFLICT")
	ready := get("")[1]
	if ready.ReturnState != "ready" || ready.ReturnResponsibility != "payer" || ready.ReturnSignature != "" || ready.CanReviewReturn || ready.LiabilityQuantity != "2" || ready.ReturnCharged != "0" {
		t.Fatal("wrong return status", ready)
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action='review_surplus' AND result='success' AND target_id=?", paid).Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate responsibility", count, err)
	}
	balance("", "18014430.509482086", 7)
	checkAppSurplusHTTP(t, svc, user, userIdx, origin, call, key, collector, exact, rest.Idx)
	if get("")[1].ReturnState != "authorized" {
		t.Fatal("operator cannot see wallet authorization")
	}
	checkAppBaseSurplusHTTP(t, svc, admin, user, userIdx, origin, call, exec, read)
	// Shared TON addresses can serve multiple payers with identical terms.
	// An invalid memo must not pick a beneficiary by amount, address or time.
	addr = exec("INSERT INTO chain_receive_address(network,owner,route) VALUES('ton-testnet','shared-wallet','ton_memo')")
	memo := "dw:" + strings.Repeat("a", 32)
	exec(`INSERT INTO chain_receive_request(request_key,address_id,payment_reference,purpose,beneficiary_id,payer_owner,asset_id,amount_atoms,opens_at,expires_at)
        VALUES('internal-only-ton',?,?,'merchant_payment',1,'sender','ton-testnet:ton','100',100,200)`, addr, memo)
	for index, note := range []string{memo, "unreadable"} {
		body := cell.BeginCell().MustStoreUInt(0, 32).MustStoreStringSnake(note).EndCell()
		raw := fmt.Sprintf(`{"Transaction":{"transactions":[{"now":150,"in_msg":{"message_content":{"hash":"%s","body":"%s"}}}]}}`,
			base64.StdEncoding.EncodeToString(body.Hash()), base64.StdEncoding.EncodeToString(body.ToBOC()))
		tx = exec(`INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
            VALUES('ton-testnet',?,3,'sender','0',REPEAT('c',64),?)`, fmt.Sprintf("memo-%d", index), raw)
		exec(`INSERT INTO chain_transfer_event(transaction_id,event_kind,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
            VALUES(?,'ton_incoming',0,'ton-testnet:ton','','',9,'sender','sender','shared-wallet','shared-wallet','100')`, tx)
	}
	var verified, missing bool
	for _, item := range read("") {
		switch item.Signature {
		case "memo-0":
			verified = item.MerchantIdx != "" && item.IncludedAt == 150000 && slices.Equal(item.Issues, []string{"unmatched"})
		case "memo-1":
			missing = item.MerchantIdx == "" && item.ExpectedSender == "" && slices.Equal(item.Issues, []string{"no_request"})
		}
	}
	if !verified || !missing {
		t.Fatal("TON memo routing", verified, missing)
	}
	checkAppTONSurplusHTTP(t, admin, user, userIdx, origin, call, exec, read)
	checkAppSolSupplementHTTP(t, db, admin, user, userIdx, origin, call, exec, read)
	checkSolCreditReviewHTTP(t, db, admin, user, call, exec, read)
}

func checkSolCreditReviewHTTP(t *testing.T, db *sql.DB, admin, user string, call orderHTTPCall, exec func(string, ...any) int64, read func(string) []types.AdminExceptionItem) {
	t.Helper()
	var f struct {
		Quote                      chainassets.DepositPreview
		AcceptedAt                 time.Time
		UserSignature, TxSignature string
		Slot                       int64
	}
	raw, err := os.ReadFile("../../../tests/integration/testdata/sol-credit-devnet.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	q := f.Quote
	id := exec("INSERT INTO user(nickname) VALUES('credit-recipient')")
	snapshot, _ := json.Marshal(q)
	exec("INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,?,?,?,?)", q.QuoteIdx, id, snapshot, time.UnixMilli(q.ExpiresAt).UTC(), f.AcceptedAt)
	exec(`INSERT INTO sol_deposit_order(quote_idx,order_idx,message_base64,message_sha256,last_valid_height,review_after,user_signature,accepted_at,execution_state,sponsor_policy,tx_signature,actual_lamports_fee,finalized_slot)
 VALUES(?,?,?,?,?,?,?,?,'finalized','devnet-sol-single-order-v1',?,10000,?)`, q.QuoteIdx, q.SolOrderIdx, q.SolMessage, q.MessageSHA256, q.SolLastValidHeight, time.UnixMilli(q.SolReviewAt).UTC(), f.UserSignature, f.AcceptedAt, f.TxSignature, f.Slot)
	const scope = "?scope=credit"
	items := read(scope)
	if len(items) != 1 {
		t.Fatal("pending credit", items)
	}
	r := items[0]
	if !r.CanCredit || r.AmountUsd != q.NetUSD || r.FeeSol != q.MaxGas || r.GasUsd != q.GasUSD || r.PayerIdx != r.UserIdx || r.UserIdx == "" || r.DepositOrderIdx != q.SolOrderIdx || r.Slot != f.Slot || r.Signature != f.TxSignature || r.CanMatch || r.CanReviewReturn {
		t.Fatal("incorrect credit evidence", r)
	}
	url := "/v1/admin/exceptions/" + r.Idx
	req := types.CreditSolDepositRequest{OrderIdx: r.DepositOrderIdx, Signature: r.Signature, UserIdx: r.UserIdx, AmountUsd: r.AmountUsd, Reason: "checked finalized transfer"}
	path := url + "/credit-sol-deposit"
	call("POST", path, user, req, 401, "UNAUTHENTICATED")
	handoff := types.AssignExceptionRequest{Kind: r.Kind, Signature: r.Signature, Owner: "reviewer", MissingEvidence: "review original transfer", NextCheckAt: time.Now().Add(time.Hour).UnixMilli()}
	call("POST", url+"/assign", admin, handoff, 200, "OK")
	if len(read(scope+"&dueOnly=true")) != 0 {
		t.Fatal("scheduled credit included")
	}
	call("POST", path, admin, req, 409, "CONFLICT")
	req.Revision = 1
	wrong := req
	wrong.AmountUsd = "99.00"
	call("POST", path, admin, wrong, 409, "CONFLICT")
	wrong = req
	wrong.UserIdx = "01234567890123456"
	call("POST", path, admin, wrong, 409, "CONFLICT")
	wrong = req
	wrong.Signature = base58.Encode(make([]byte, 64))
	call("POST", path, admin, wrong, 409, "CONFLICT")
	var first types.CreditSolDepositData
	for i := range 2 {
		_, result := call("POST", path, admin, req, 200, "OK")
		var v types.CreditSolDepositData
		if err = json.Unmarshal(result, &v); err != nil || v.AmountUsd != r.AmountUsd || v.CreditedAt <= 0 || v.VoucherIdx == "" || v.OrderIdx != r.DepositOrderIdx || v.UserIdx != r.UserIdx || i > 0 && first != v {
			t.Fatal(v, err)
		}
		first = v
	}
	var n int
	if err = db.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action='credit_sol_deposit' AND result='success'").Scan(&n); err != nil || n != 1 || len(read(scope)) != 0 {
		t.Fatal("duplicate audit or open credit", n, err)
	}
	call("POST", url+"/assign", admin, handoff, 409, "CONFLICT")
}
