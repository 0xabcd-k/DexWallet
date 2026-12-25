//go:build integration

package server

import (
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func checkAppSolSupplementHTTP(t *testing.T, db *sql.DB, admin, user, userIdx string, origin *string, call orderHTTPCall, exec func(string, ...any) int64, read func(string) []types.AdminExceptionItem) {
	t.Helper()
	const desk = "/v1/admin/exceptions/"
	const app = "/v1/user/sol-supplements/"
	old := *origin
	defer func() { *origin = old }()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	dest, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	wallet, collector := base58.Encode(pub), base58.Encode(dest)
	sign := func(msg string) string { return base58.Encode(ed25519.Sign(key, []byte(msg))) }
	addr := exec("INSERT INTO chain_receive_address(network,owner,route) VALUES('solana-devnet',?,'single_use')", collector)
	exec(`INSERT INTO chain_receive_request(request_key,address_id,payment_reference,purpose,beneficiary_id,payer_owner,asset_id,amount_atoms,opens_at,expires_at)
 VALUES('supplement-sol',?,'','merchant_payment',1,?,'solana-devnet:sol','1000000000',100,200)`, addr, wallet)
	pay := func(slot int, amount, source, feePayer, evidence string) string {
		sig := sign(fmt.Sprint(slot))
		tx := exec(`INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
 VALUES('solana-devnet',?,?,?,'5000',REPEAT('a',64),?)`, sig, slot, feePayer, evidence)
		exec(`INSERT INTO chain_transfer_event(transaction_id,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
 VALUES(?,0,'solana-devnet:sol',?,'',9,?,?,?,?,?)`, tx, chainreceipt.SystemProgram, source, source, collector, collector, amount)
		return sig
	}
	const during = `{"Transaction":{"blockTime":150}}`
	const reserved = `{"Transaction":{"blockTime":150,"transaction":{"message":{"instructions":[{"programId":"MemoSq4gqABAXKb96qnH8TysNcWxMyWCqXgDLGmfcHr","parsed":"dexwallet:merchant:01234567890123456:0123456789abcdef0123456789abcdef"}]}}}}`
	first := pay(91, "700000000", wallet, wallet, during)
	second := pay(92, "300000000", wallet, wallet, during)
	wrong := pay(93, "300000001", wallet, wallet, during)
	late := pay(94, "300000000", wallet, wallet, `{"Transaction":{"blockTime":200}}`)
	sponsor := pay(95, "300000000", wallet, collector, during)
	other := base58.Encode(make([]byte, 32))
	foreign := pay(96, "300000000", other, other, during)
	dedicated := pay(97, "300000000", wallet, wallet, reserved)
	earlier := pay(90, "300000000", wallet, wallet, during)
	find := func() map[string]types.AdminExceptionItem {
		rows := make(map[string]types.AdminExceptionItem)
		for _, r := range read("?scope=receipt") {
			rows[r.Signature] = r
		}
		return rows
	}
	rows := find()
	a, b := rows[first], rows[second]
	if !a.CanPrepareSupplement || a.ShortQuantity != "0.3" || b.ShortQuantity != "0.7" || b.RequestIdx != a.RequestIdx {
		t.Fatal("missing payment shortfall", a, b)
	}
	before := func() int {
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM ledger_voucher").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}()
	review := types.ReviewSolShortfallRequest{RequestIdx: a.RequestIdx, Signature: first, Reason: "verified shortfall", Responsibility: "payer"}
	call("POST", desk+a.Idx+"/review-sol-shortfall", user, review, 401, "UNAUTHENTICATED")
	call("POST", desk+a.Idx+"/review-sol-shortfall", admin, review, 409, "CONFLICT")
	path := desk + a.Idx + "/prepare-sol-supplement"
	in := types.PrepareSolSupplementRequest{RequestIdx: a.RequestIdx, Signature: first, SecondEventIdx: rows[wrong].Idx, Reason: "verified two receipts"}
	call("POST", path, user, in, 401, "UNAUTHENTICATED")
	for _, invalid := range []string{wrong, late, sponsor, foreign, dedicated, earlier} {
		if rows[invalid].Idx == "" {
			t.Fatal("missing test receipt", invalid)
		}
		if invalid != wrong && invalid != earlier && rows[invalid].CanPrepareSupplement {
			t.Fatal("ineligible payment", rows[invalid])
		}
		in.SecondEventIdx = rows[invalid].Idx
		call("POST", path, admin, in, 409, "CONFLICT")
	}
	in.SecondEventIdx = b.Idx
	call("POST", desk+a.Idx+"/prepare-base-supplement", admin, in, 409, "CONFLICT")
	call("POST", desk+a.Idx+"/prepare-ton-supplement", admin, in, 409, "CONFLICT")
	for range 2 {
		call("POST", path, admin, in, 200, "OK")
	}
	rows = find()
	if rows[first].SupplementPartnerIdx != b.Idx || rows[second].SupplementPartnerIdx != a.Idx || rows[first].CanPrepareSupplement || rows[second].LiabilityQuantity != "0.3" || rows[first].LiabilityQuantity != "0.7" {
		t.Fatal("pair did not remain pending", rows[first], rows[second])
	}
	attribution := chainreceipt.NewAttribution(sqlx.NewSqlConnFromDB(db), nil)
	check := func(done bool) {
		r, err := attribution.Find(t.Context(), "supplement-sol")
		if err != nil || (r.Event != nil) != done || (r.Supplement != nil) != done || done && (r.Event.Signature != first || r.Supplement.Signature != second) {
			t.Fatal("attribution", r, err)
		}
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM ledger_voucher").Scan(&n); err != nil || n != before {
			t.Fatal("unexpected voucher", n, err)
		}
	}
	check(false)
	until := time.Now().Unix() + 300
	req := types.SolSupplementListRequest{Page: 1, Wallet: wallet, ReadUntil: until, ReadSignature: sign(fmt.Sprintf("DexWallet SOL supplement inquiry v1\nNetwork: solana-devnet\nAccount: %s\nWallet: %s\nRead paired receipts only. No allocation, payment or fee authorization.\nValid until (Unix): %d", userIdx, wallet, until))}
	*origin = ""
	call("POST", app+"list", user, req, 403, "PERMISSION_DENIED")
	*origin = httpapi.TestAppOrigin
	const short = "/v1/user/sol-shortfalls/list"
	access := types.SolShortfallListRequest{Page: 1, Wallet: wallet, ReadUntil: until, ReadSignature: req.ReadSignature}
	call("POST", short, user, access, 403, "PERMISSION_DENIED")
	access.ReadSignature = sign(fmt.Sprintf("DexWallet SOL shortfall inquiry v1\nNetwork: solana-devnet\nAccount: %s\nWallet: %s\nRead shortfalls and get quotes only. No payment or fee authorization.\nValid until (Unix): %d", userIdx, wallet, until))
	*origin = ""
	call("POST", short, user, access, 403, "PERMISSION_DENIED")
	*origin = httpapi.TestAppOrigin
	call("POST", short, user, access, 200, "OK")
	access.AssetId = chainassets.SolanaDevnetUSDC
	call("POST", short, user, access, 403, "PERMISSION_DENIED")
	access.ReadSignature = sign(fmt.Sprintf("DexWallet USDC shortfall inquiry v1\nNetwork: solana-devnet\nMint: %s\nDecimals: 6\nAccount: %s\nWallet: %s\nRead shortfalls and get quotes only. No payment or fee authorization.\nValid until (Unix): %d", chainassets.DevnetUSDCMint, userIdx, wallet, until))
	call("POST", short, user, access, 200, "OK")
	access.AssetId = chainassets.SolanaDevnetTestUSDTPrefix + wallet
	call("POST", short, user, access, 403, "PERMISSION_DENIED")
	wrongAsset := req
	wrongAsset.AssetId = chainassets.SolanaDevnetUSDC
	call("POST", app+"list", user, wrongAsset, 403, "PERMISSION_DENIED")
	wrongAsset.ReadSignature = sign(fmt.Sprintf("DexWallet USDC supplement inquiry v1\nNetwork: solana-devnet\nMint: %s\nDecimals: 6\nAccount: %s\nWallet: %s\nRead paired receipts only. No allocation, payment or fee authorization.\nValid until (Unix): %d", chainassets.DevnetUSDCMint, userIdx, wallet, until))
	_, raw := call("POST", app+"list", user, wrongAsset, 200, "OK")
	var tokens types.SolSupplementListData
	if err := json.Unmarshal(raw, &tokens); err != nil || len(tokens.Items) != 0 {
		t.Fatal("SOL pair in USDC list", tokens, err)
	}
	bad := req
	bad.ReadUntil--
	call("POST", app+"list", user, bad, 403, "PERMISSION_DENIED")
	list := func(size int) types.SolSupplementItem {
		_, raw := call("POST", app+"list", user, req, 200, "OK")
		var out types.SolSupplementListData
		if err := json.Unmarshal(raw, &out); err != nil || len(out.Items) != size || out.HasMore {
			t.Fatal(out, err)
		}
		if size == 0 {
			return types.SolSupplementItem{}
		}
		return out.Items[0]
	}
	proposal := list(1)
	if proposal.AssetId != chainassets.SolanaDevnetSOL || proposal.Mint != "" || proposal.TotalAtoms != proposal.TotalLamports || proposal.First.Atoms != "700000000" || proposal.Second.Atoms != proposal.Second.Lamports {
		t.Fatal("incorrect SOL units", proposal)
	}
	if proposal.Confirmed || proposal.First.Signature != first || proposal.Second.Signature != second || proposal.TotalLamports != "1000000000" || proposal.MerchantIdx != a.MerchantIdx {
		t.Fatal(proposal)
	}
	confirm := func(p types.SolSupplementItem) types.SolSupplementConfirmRequest {
		msg := fmt.Sprintf("DexWallet SOL supplement v1\nNetwork: solana-devnet\nAccount: %s\nWallet: %s\nCollector: %s\nMerchant: %s\nRequest: %s\nProposal: %s\nFirst: %s %s 0 700000000\nSecond: %s %s 0 300000000\nTotal lamports: 1000000000\nApply these two receipts only. No new transfer or fee.\nValid until (Unix): %d", userIdx, wallet, collector, a.MerchantIdx, a.RequestIdx, p.ProposalIdx, a.Idx, first, b.Idx, second, until)
		return types.SolSupplementConfirmRequest{RequestIdx: a.RequestIdx, ProposalIdx: p.ProposalIdx, SignedUntil: until, WalletSignature: sign(msg)}
	}
	cmd := confirm(proposal)
	invalid := cmd
	invalid.WalletSignature = req.ReadSignature
	call("POST", app+"confirm", user, invalid, 403, "PERMISSION_DENIED")
	*origin = old
	call("POST", desk+b.Idx+"/assign", admin, types.AssignExceptionRequest{Kind: "receipt", Signature: second, Owner: "reviewer", MissingEvidence: "confirm recipient", NextCheckAt: time.Now().Add(time.Hour).UnixMilli()}, 200, "OK")
	*origin = httpapi.TestAppOrigin
	list(0)
	call("POST", app+"confirm", user, cmd, 409, "CONFLICT")
	check(false)
	*origin = old
	call("POST", path, admin, in, 200, "OK")
	*origin = httpapi.TestAppOrigin
	fresh := list(1)
	if fresh.ProposalIdx == proposal.ProposalIdx {
		t.Fatal("reused stale proposal")
	}
	call("POST", app+"confirm", user, cmd, 409, "CONFLICT")
	for range 2 {
		call("POST", app+"confirm", user, confirm(fresh), 200, "OK")
	}
	if !list(1).Confirmed {
		t.Fatal("confirmation lost")
	}
	check(true)
	*origin = old
	rows = find()
	if rows[first].Idx != "" || rows[second].Idx != "" || rows[wrong].Idx == "" {
		t.Fatal("wrong pending receipts")
	}
	call("POST", desk+a.Idx+"/match", admin, types.MatchReceiptRequest{Signature: first, RequestIdx: a.RequestIdx, Reason: "already paired"}, 409, "CONFLICT")
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action='prepare_sol_supplement' AND result='success'").Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}
