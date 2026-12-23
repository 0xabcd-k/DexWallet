//go:build integration

package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
)

const lookupPath = "/v1/admin/users/lookup"

func readManagedUser(t *testing.T, call orderHTTPCall, admin, by, value string) types.ManagedUserDetails {
	t.Helper()
	_, raw := call("POST", lookupPath, admin, types.ManagedUserLookupRequest{By: by, Value: value}, 200, "OK")
	var u types.ManagedUserDetails
	if err := json.Unmarshal(raw, &u); err != nil || u.Idx == "" || u.CreatedAt <= 0 || len(u.Accounts) != 3 {
		t.Fatal("user lookup", err, u)
	}
	return u
}

func checkManagedUser(t *testing.T, s *shared.ServiceContext, admin, merchant, userToken string, payer int64, refund types.AccountEntry, payment string, call orderHTTPCall) {
	t.Helper()
	idx, err := s.UserIdx.Encode(payer)
	if err != nil {
		t.Fatal(err)
	}
	input := types.ManagedUserLookupRequest{By: bo.LookupUserIdx, Value: idx}
	const users = "/v1/admin/users/"
	path := users + idx + "/account-entries"
	for _, token := range []string{merchant, userToken} {
		call("POST", lookupPath, token, input, 401, "UNAUTHENTICATED")
		call("GET", path, token, nil, 401, "UNAUTHENTICATED")
	}
	for _, q := range []types.ManagedUserLookupRequest{{By: bo.LookupEmail, Value: "bad"}, {By: bo.LookupTelegram, Value: "-1"}, {By: bo.LookupTelegram, Value: "@shop"}, {By: bo.LookupUserIdx, Value: "1"}} {
		call("POST", lookupPath, admin, q, 400, "INVALID_ARGUMENT")
	}
	const tg = "9007199254740993"
	if _, err = s.DB.Exec("INSERT INTO telegram_identity (user_id,telegram_user_id,username,first_name,bound_at,binding_version) VALUES (?,?,'reader','Test',UTC_TIMESTAMP(6),1)", payer, tg); err != nil {
		t.Fatal(err)
	}
	for _, q := range []types.ManagedUserLookupRequest{input, {By: bo.LookupEmail, Value: " order-payer-a@EXAMPLE.COM "}, {By: bo.LookupTelegram, Value: tg}} {
		u := readManagedUser(t, call, admin, q.By, q.Value)
		if u.Idx != idx || u.Email != "order-payer-a@example.com" || u.TelegramId != tg || u.TelegramUsername != "reader" ||
			u.Accounts[0].Kind != am.KindUSD || u.Accounts[0].Balance != "80.00" || u.Accounts[0].HeldBalance != "0.00" || u.Accounts[1].Balance != "0.00" || u.Accounts[2].Balance != "0" || u.ProProgress != "0" {
			t.Fatal("wrong owner or balances", u)
		}
	}
	call("POST", lookupPath, admin, types.ManagedUserLookupRequest{By: bo.LookupEmail, Value: "Order-payer-a@example.com"}, 404, "NOT_FOUND")
	if _, err = s.DB.Exec("UPDATE telegram_identity SET user_id=NULL,bound_at=NULL,binding_version=binding_version+1 WHERE telegram_user_id=?", tg); err != nil {
		t.Fatal(err)
	}
	call("POST", lookupPath, admin, types.ManagedUserLookupRequest{By: bo.LookupTelegram, Value: tg}, 404, "NOT_FOUND")
	if u := readManagedUser(t, call, admin, bo.LookupUserIdx, idx); u.TelegramId != "" || u.TelegramUsername != "" {
		t.Fatal("detached identity", u)
	}
	read := func(p string) types.AccountEntriesData {
		t.Helper()
		_, raw := call("GET", p, admin, nil, 200, "OK")
		var page types.AccountEntriesData
		if err := json.Unmarshal(raw, &page); err != nil || page.Entries == nil || strings.Contains(string(raw), refund.MerchantOrderToken) || strings.Contains(string(raw), "merchantOrderToken") {
			t.Fatal("invalid or private statement", err)
		}
		return page
	}
	call("GET", path+"?before=invalid", admin, nil, 400, "INVALID_ARGUMENT")
	first := read(path + "?kind=usd_balance&limit=1")
	if len(first.Entries) != 1 || first.NextCursor == "" || first.Entries[0].BusinessIdx != refund.BusinessIdx || first.Entries[0].VoucherIdx != refund.VoucherIdx || first.Entries[0].BalanceAfter != "80.00" {
		t.Fatal(first)
	}
	next := read(path + "?kind=usd_balance&limit=1&before=" + first.NextCursor)
	if len(next.Entries) != 1 || next.Entries[0].BusinessIdx != payment || next.Entries[0].BalanceAfter != "67.50" {
		t.Fatal(next)
	}
	if r := read(path + "?kind=task_points"); len(r.Entries) != 0 {
		t.Fatal(r)
	}
	other := readManagedUser(t, call, admin, bo.LookupEmail, "order-payer-b@example.com")
	r := read(users + other.Idx + "/account-entries?before=" + first.NextCursor)
	if len(r.Entries) != 1 || r.Entries[0].Amount != "80.00" || r.Entries[0].BusinessIdx == payment {
		t.Fatal("cursor escaped owner", r)
	}
}

func changeRestriction(t *testing.T, call orderHTTPCall, admin, idx, scope, operation string) types.TransactionRestrictions {
	t.Helper()
	previous := readManagedUser(t, call, admin, bo.LookupUserIdx, idx).Restrictions
	req := types.ChangeTransactionRestrictionRequest{Scope: scope, Operation: operation, Revision: previous.Revision, Reason: "reviewed transaction"}
	_, raw := call("PUT", "/v1/admin/users/"+idx+"/transaction-restrictions", admin, req, 200, "OK")
	var result types.TransactionRestrictions
	if err := json.Unmarshal(raw, &result); err != nil || result.Revision != previous.Revision+1 || slices.Contains(result.Scopes, scope) != (operation == "restrict") {
		t.Fatal("transaction restriction", err, previous, result)
	}
	return result
}

func checkPaymentRestrictions(t *testing.T, s *shared.ServiceContext, call orderHTTPCall, admin, merchant, payer, idx, recipient string, payment types.PayMerchantBalanceRequest) {
	t.Helper()
	url := "/v1/admin/users/" + idx + "/transaction-restrictions"
	req := types.ChangeTransactionRestrictionRequest{Scope: "transfer", Operation: "restrict", Reason: "reviewed transaction"}
	for _, token := range []string{merchant, payer} {
		call("PUT", url, token, req, 401, "UNAUTHENTICATED")
	}
	bad := req
	bad.Scope = "all"
	call("PUT", url, admin, bad, 400, "INVALID_ARGUMENT")
	bad = req
	bad.Reason = "   "
	call("PUT", url, admin, bad, 400, "INVALID_ARGUMENT")
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit ADD CONSTRAINT test_restriction_audit CHECK (action<>'transaction_restriction' OR result<>'success')"); err != nil {
		t.Fatal(err)
	}
	call("PUT", url, admin, req, 500, "INTERNAL_ERROR")
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit DROP CHECK test_restriction_audit"); err != nil {
		t.Fatal(err)
	}
	if r := readManagedUser(t, call, admin, bo.LookupUserIdx, idx).Restrictions; r.Revision != 0 || len(r.Scopes) != 0 {
		t.Fatal("restriction survived failed audit", r)
	}
	changeRestriction(t, call, admin, idx, "transfer", "restrict")
	call("POST", "/v1/user/transfers", payer, map[string]string{"recipientIdx": recipient, "amount": "1.00", "requestKey": "scope_transfer_one"}, 423, "TRANSACTION_RESTRICTED")
	changeRestriction(t, call, admin, idx, "merchant_payment", "restrict")
	call("POST", "/v1/user/merchant-checkout/pay-balance", payer, payment, 423, "TRANSACTION_RESTRICTED")
	r := changeRestriction(t, call, admin, idx, "merchant_payment", "restore")
	if !slices.Equal(r.Scopes, []string{"transfer"}) {
		t.Fatal("another scope changed", r)
	}
	// The merchant permission went through a full cycle. An earlier screen must
	// not be able to reapply its decision even when the visible state matches.
	req.Revision = 1
	req.Scope = "merchant_payment"
	call("PUT", url, admin, req, 409, "CONFLICT")
	_, raw := call("GET", "/v1/user/transfer-policy", payer, nil, 200, "OK")
	var policy types.TransferPolicyData
	if err := json.Unmarshal(raw, &policy); err != nil || !policy.TransferRestricted || policy.MerchantPaymentRestricted || policy.UsedToday != "0.00" || policy.RestrictedUntil != "" {
		t.Fatal("user policy", err, policy)
	}
	var count int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action=? AND target_realm=? AND result='success' AND reason=? AND before_value='merchant_payment restricted v2' AND after_value='merchant_payment allowed v3'", bo.ActionTransactionRestriction, bo.Product, req.Reason).Scan(&count); err != nil || count != 1 {
		t.Fatal("restriction audit", err, count)
	}
}
