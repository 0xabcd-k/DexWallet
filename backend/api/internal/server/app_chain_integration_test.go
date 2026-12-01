//go:build integration

package server

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
)

// Exercise the registered HTTP routes with an authenticated central session.
// The App-only middleware runs before a request can enter a funding handler.
func checkMiniChainAccessHTTP(t *testing.T, token string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	for _, network := range []string{"ton", "tron", "base", "sol"} {
		call("GET", "/v1/user/"+network+"-deposit-orders/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", token, nil, 404, "NOT_FOUND")
	}
	for _, path := range []string{
		"/chain-assets", "/withdrawal-channel", "/deposit-quotes/sample",
		"/ton-beneficiary-payments", "/tron-beneficiary-payments", "/base-beneficiary-payments", "/sol-beneficiary-payments",
	} {
		call("GET", "/v1/user"+path, token, nil, 403, "PERMISSION_DENIED")
	}
	for _, path := range []string{
		"/chain-assets/balances", "/chain-transfer-targets/resolve", "/chain-transfers/preview",
		"/deposit-quotes/preview", "/deposit-quotes/confirm", "/sol-deposit-orders/prepare",
		"/ton-deposit-orders/authorize", "/tron-deposit-orders/authorize", "/base-deposit-orders/authorize", "/sol-deposit-orders/authorize",
		"/withdrawals/quote", "/withdrawals/ton-usdt-preview", "/withdrawals/ton-preview", "/withdrawals/nile-trx-preview",
		"/withdrawals/base-usdc-preview", "/withdrawals/base-eth-preview", "/withdrawals/sample/confirm", "/withdrawals/sample/cancel",
	} {
		call("POST", "/v1/user"+path, token, struct{}{}, 403, "PERMISSION_DENIED")
	}
}

func checkBaseDepositStatusHTTP(t *testing.T, s *shared.ServiceContext, ownerToken, otherToken string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	raw, err := os.ReadFile("../../../logic/chainreceipt/testdata/base-usdc-self-deposit.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct{ Quote chainassets.DepositPreview }
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	q := f.Quote
	_, owner, err := s.Tokens.Parse(ownerToken)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec("INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,?,?,?,?)", q.QuoteIdx, owner, snapshot, time.UnixMilli(q.ExpiresAt).UTC(), time.UnixMilli(q.QuotedAt).UTC()); err != nil {
		t.Fatal(err)
	}
	path := "/v1/user/base-deposit-orders/" + q.QuoteIdx
	call("GET", path, otherToken, nil, 404, "NOT_FOUND")
	_, body := call("GET", path, ownerToken, nil, 200, "OK")
	var order types.BaseDepositOrderData
	if err = json.Unmarshal(body, &order); err != nil || order.QuoteIdx != q.QuoteIdx || order.State != deposit.BaseQuoteExpired || order.CreditedUsd != "" {
		t.Fatal("incorrect original Base status", err)
	}
}
