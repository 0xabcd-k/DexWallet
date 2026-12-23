//go:build integration

package server

import (
	"encoding/json"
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
