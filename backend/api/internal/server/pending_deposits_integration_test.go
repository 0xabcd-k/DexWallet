//go:build integration

package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
)

const pendingPath = "/v1/user/pending-deposits"

type pendingHTTPCall func(string, string, string, any, int, string) (http.Header, json.RawMessage)

func readPendingPage(t *testing.T, call pendingHTTPCall, token, before string) types.PendingDepositsData {
	t.Helper()
	_, raw := call("GET", pendingPath+"?before="+before, token, nil, 200, "OK")
	var page types.PendingDepositsData
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields() // A progress response must not expose signing or wallet data.
	if err := decoder.Decode(&page); err != nil || page.Items == nil {
		t.Fatalf("invalid pending deposit page: %s", raw)
	}
	return page
}

func checkPendingDepositsHTTP(t *testing.T, s *shared.ServiceContext, owner, other int64, token, otherToken string, call pendingHTTPCall) {
	t.Helper()
	call("GET", pendingPath, "", nil, 401, "UNAUTHENTICATED")
	call("GET", pendingPath+"?before=bad", token, nil, 400, "INVALID_ARGUMENT")
	at := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	id := func(n int) string { return fmt.Sprintf("%032x", n) }
	quote := func(n int, owner int64, terms map[string]any, expiry time.Time) {
		t.Helper()
		terms["TargetUSD"] = "12.50"
		raw, err := json.Marshal(terms)
		if err != nil {
			t.Fatal(err)
		}
		exec("INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,?,?,?,?)", id(n), owner, raw, expiry, at)
	}
	future, expired := at.Add(time.Hour), at.Add(time.Second)
	base := map[string]any{"AssetID": chainassets.BaseSepoliaETH, "BaseValidBefore": future.Unix()}
	for n := 1; n <= 21; n++ {
		switch n {
		case 16:
			quote(n, owner, map[string]any{"AssetID": "ton-testnet:ton", "TON": map[string]int64{"ValidUntil": future.Unix()}}, future)
		case 17:
			quote(n, owner, map[string]any{"AssetID": chainassets.TRONNileTRX, "TRONReference": map[string]string{"ID": id(n)}}, future)
		case 19:
			quote(n, owner, map[string]any{"AssetID": "ton-testnet:ton", "TON": map[string]int64{"ValidUntil": future.Unix()}}, expired)
			exec("INSERT INTO ton_deposit_order(quote_idx,auth_hash,user_signature,order_signature,accepted_at,state) VALUES(?,?,?,?,?,?)", id(n), id(n), "", "", at, deposit.TonReview)
		case 20:
			quote(n, owner, map[string]any{"AssetID": chainassets.TRONNileTRX, "TRONReference": map[string]string{"ID": id(n)}}, expired)
			exec("INSERT INTO tron_deposit_order(quote_idx,tx_id,user_signature,order_signature,accepted_at,state) VALUES(?,?,?,?,?,?)", id(n), id(n), "", "", at, deposit.TronSigned)
		case 21:
			quote(n, owner, map[string]any{"AssetID": chainassets.SolanaDevnetSOL, "SolOrderIdx": id(101)}, future)
		default:
			quote(n, owner, base, future)
		}
	}
	quote(22, owner, base, expired)
	quote(23, owner, map[string]any{"AssetID": chainassets.BaseSepoliaETH}, future)
	quote(24, owner, map[string]any{"AssetID": chainassets.BaseSepoliaETH, "BaseValidBefore": future.Unix(), "Beneficiary": map[string]int64{"UserID": other}}, future)
	quote(25, other, base, future)
	exec("INSERT INTO base_deposit_order(quote_idx,asset_id,user_signature,accepted_at,state,sponsor,signed_wire) VALUES(?,?,?,?,?,?,?)", id(18), chainassets.BaseSepoliaETH, "", at, deposit.Accepted, "", "")

	page := readPendingPage(t, call, token, "")
	if len(page.Items) != 20 || page.NextCursor != id(2) {
		t.Fatal("page size or cursor", page)
	}
	for i, row := range page.Items {
		if row.QuoteIdx != id(21-i) || row.ConfirmedAt != at.UnixMilli() || row.TargetUsd != "12.50" {
			t.Fatal("incorrect order or terms", row)
		}
	}
	if row := page.Items[0]; row.OrderIdx != id(101) || row.State != deposit.AwaitingSignature || row.AssetId != chainassets.SolanaDevnetSOL {
		t.Fatal("incorrect unsigned Solana order", row)
	}
	if page.Items[1].State != deposit.TronSigned || page.Items[2].State != deposit.TonReview || page.Items[3].State != deposit.Accepted || page.Items[3].OrderIdx != id(18) {
		t.Fatal("incorrect execution progress", page.Items[1:4])
	}
	// An unsigned cursor disappearing on expiry must not skip older uncredited orders.
	exec("UPDATE deposit_quote_confirmation SET quote_expires_at=? WHERE quote_idx=?", expired, page.NextCursor)
	tail := readPendingPage(t, call, token, page.NextCursor)
	if len(tail.Items) != 1 || tail.Items[0].QuoteIdx != id(1) || tail.NextCursor != "" {
		t.Fatal("page after expired cursor", tail)
	}
	if foreign := readPendingPage(t, call, token, id(25)); len(foreign.Items) != 0 {
		t.Fatal("foreign cursor returned orders", foreign)
	}
	if otherPage := readPendingPage(t, call, otherToken, ""); len(otherPage.Items) != 1 || otherPage.Items[0].QuoteIdx != id(25) {
		t.Fatal("uncredited beneficiary or another payer visible", otherPage)
	}
}
