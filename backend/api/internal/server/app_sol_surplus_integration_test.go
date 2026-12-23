//go:build integration

package server

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/mr-tron/base58"
)

func checkAppSurplusHTTP(t *testing.T, s *shared.ServiceContext, token, idx string, origin *string, call orderHTTPCall, key ed25519.PrivateKey, collector, incoming, eventIdx string) {
	t.Helper()
	const path = "/v1/user/sol-surplus-returns/"
	const sponsor = "DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN"
	wallet := base58.Encode(key.Public().(ed25519.PublicKey))
	now := time.Now().Unix()
	sign := func(msg string) string { return base58.Encode(ed25519.Sign(key, []byte(msg))) }
	req := types.SolSurplusListRequest{Page: 1, Access: types.SolSurplusAccess{Wallet: wallet, ReadUntil: now + 300, ReadSignature: "invalid"}}
	oldOrigin := *origin
	defer func() { *origin = oldOrigin }()
	*origin = ""
	call("POST", path+"list", token, req, 403, "PERMISSION_DENIED")
	*origin = httpapi.TestAppOrigin
	call("POST", path+"list", "", req, 401, "UNAUTHENTICATED")
	call("POST", path+"list", token, req, 403, "PERMISSION_DENIED")
	req.Access.ReadSignature = sign(fmt.Sprintf("DexWallet SOL surplus inquiry v1\nNetwork: solana-devnet\nAccount: %s\nWallet: %s\nRead refunds and request quotes only. No payment or fee authorization.\nValid until (Unix): %d", idx, wallet, now+300))
	_, data := call("POST", path+"list", token, req, 200, "OK")
	var list types.SolSurplusListData
	if err := json.Unmarshal(data, &list); err != nil || len(list.Items) != 1 || list.Items[0].State != "ready" || list.Items[0].EventIdx != eventIdx || list.Items[0].Incoming != incoming || list.Items[0].PendingLamports != "2000000000" {
		t.Fatal(list, err)
	}
	var fee atomic.Int64
	fee.Store(2000000000)
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Method string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var value any
		switch req.Method {
		case "getGenesisHash":
			value = "EtWTRABZaYq6iMfeYKouRu166VU2xqa1wcaWoxPkrZBG"
		case "getLatestBlockhash":
			value = chainassets.SolanaBlock{Blockhash: "F1VvomZpGxaB9taEwSuT1WwAaqP99RYjQXoEkodmvxhA", LastValidBlockHeight: 500}
		case "getBlockHeight":
			value = 499
		case "getFeeForMessage":
			value = fee.Load()
		case "getMultipleAccounts":
			a := map[string]any{"owner": solanaspl.SystemProgram, "lamports": 4000000000, "executable": false, "space": 0}
			value = []any{a, a}
		case "getMinimumBalanceForRentExemption":
			value = 890880
		default:
			t.Error("unexpected refund RPC", req.Method)
			return
		}
		if req.Method == "getLatestBlockhash" || req.Method == "getFeeForMessage" || req.Method == "getMultipleAccounts" {
			value = map[string]any{"context": map[string]int{"slot": 100}, "value": value}
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": value})
	}))
	defer rpc.Close()
	chain, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: rpc.URL}}, DepositQuotes: &chainassets.DepositQuoteConfig{Version: "surplus-http", AsOf: now - 5, ValidUntil: now + 300, SolanaSOLReviewAfter: time.Minute, SolanaSOL: &chainassets.SolanaDepositFeeConfig{FeePayer: sponsor, Recipient: collector}, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.SolanaDevnetSOL, USDPerCoin: "2000", EstimatedGas: "0"}}}}, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	old := s.ChainAssets
	s.ChainAssets = chain
	defer func() { s.ChainAssets = old }()
	request := types.SolSurplusQuoteRequest{Access: req.Access, EventIdx: eventIdx}
	call("POST", path+"quote", token, request, 422, "INSUFFICIENT_BALANCE")
	fee.Store(5000)
	_, data = call("POST", path+"quote", token, request, 200, "OK")
	var q types.SolSurplusItem
	if err = json.Unmarshal(data, &q); err != nil || q.NetLamports != "1999995000" || q.TotalCapLamports != "5000" || q.Sponsor != sponsor || q.Wallet != wallet || q.Collector != collector || q.Instruction != 1 || q.ValidUntil <= now {
		t.Fatal(q, err)
	}
	confirm := types.SolSurplusAuthorizeRequest{EventIdx: eventIdx, QuoteIdx: q.QuoteIdx, WalletSignature: req.Access.ReadSignature}
	call("POST", path+"authorize", token, confirm, 403, "PERMISSION_DENIED")
	confirm.WalletSignature = sign(fmt.Sprintf(`DexWallet SOL surplus refund v1
Network: solana-devnet
Incoming: %s/1
Collector: %s
Refund wallet: %s
Sponsor: %s
Previous refund:`+" "+`
Responsibility: payer
All amounts in lamports
Original excess: 2000000000
Pending: 2000000000
Already charged: 0
Network fee: 5000
Cumulative payer cap including failed attempts: 5000
Net refund: 1999995000
Valid until (Unix): %d`, incoming, collector, wallet, sponsor, q.ValidUntil))
	for range 2 {
		_, data = call("POST", path+"authorize", token, confirm, 200, "OK")
		var approved types.SolSurplusItem
		if err = json.Unmarshal(data, &approved); err != nil || approved.State != "authorized" || approved.NetLamports != q.NetLamports || approved.Outgoing != "" {
			t.Fatal(approved, err)
		}
	}
}
