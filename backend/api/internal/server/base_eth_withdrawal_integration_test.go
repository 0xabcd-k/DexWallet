//go:build integration

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
)

func checkBaseETHPreviewHTTP(t *testing.T, s *shared.ServiceContext, payer string, origin *string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	const path = "/v1/user/withdrawals/base-eth-preview"
	var fixture struct {
		Calls []struct {
			Method string
			Params []any
			Result any
		}
		Quote chainassets.BaseETHWithdrawalQuote
	}
	raw, err := os.ReadFile("../../../logic/chainassets/testdata/base-eth-withdrawal-preview.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	q := fixture.Quote
	req := map[string]string{"totalUsd": "5", "recipient": q.Recipient}
	*origin = "https://mini.example.test"
	call("POST", path, payer, req, 403, "PERMISSION_DENIED")
	*origin = "https://localhost"
	call("POST", path, payer, req, 503, "SERVICE_UNAVAILABLE")
	var originalOrderCount int
	if err = s.DB.QueryRow("SELECT COUNT(*) FROM usd_withdrawal").Scan(&originalOrderCount); err != nil {
		t.Fatal(err)
	}
	const countHolds = "SELECT COUNT(*) FROM account_hold"
	var originalHolds int
	if err = s.DB.QueryRow(countHolds).Scan(&originalHolds); err != nil {
		t.Fatal(err)
	}
	cfg := s.Config.Withdrawal
	cfg.BaseETHPreviewTreasury = q.Sender
	defer func() { cfg.BaseETHPreviewTreasury = "" }()
	old := s.ChainAssets
	defer func() { s.ChainAssets = old }()
	// Replay only RPC reads captured on Base Sepolia. Keep the economic fields
	// and block identity, and move the fixture timestamp into the current quote window.
	for _, tc := range []struct {
		name, method string
		result       any
		status       int
		code         string
	}{
		{"observed", "", nil, 200, "OK"},
		{"wrong network", "eth_chainId", "0x2105", 503, "SERVICE_UNAVAILABLE"},
		{"missing fee history", "eth_feeHistory", map[string]any{}, 503, "SERVICE_UNAVAILABLE"},
		{"gas below intrinsic cost", "eth_estimateGas", "0x1", 503, "SERVICE_UNAVAILABLE"},
		{"one wei short", "eth_getBalance", fmt.Sprintf("0x%x", q.NetWei.Add(q.FeeBudgetWei).Sub(decimal.NewFromInt(1)).BigInt()), 503, "SERVICE_UNAVAILABLE"},
		{"missing operator fee", "operator", "0x", 503, "SERVICE_UNAVAILABLE"},
		{"expired block", "stale", nil, 503, "SERVICE_UNAVAILABLE"},
		{"different exact gas", "final estimate", "0x6000", 409, "CONFLICT"},
	} {
		t.Run("base_eth_"+tc.name, func(t *testing.T) {
			node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Method string
					Params []any
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					return
				}
				for _, c := range fixture.Calls {
					if c.Method != request.Method || !reflect.DeepEqual(c.Params, request.Params) {
						continue
					}
					result := c.Result
					if c.Method == "eth_getBlockByNumber" {
						h := c.Result.(map[string]any)
						ts := time.Now().Add(-time.Second)
						if tc.method == "stale" {
							ts = ts.Add(-time.Minute)
						}
						result = map[string]any{"hash": h["hash"], "number": h["number"], "baseFeePerGas": h["baseFeePerGas"], "timestamp": fmt.Sprintf("0x%x", ts.Unix())}
					} else if c.Method == tc.method || (tc.method == "operator" && c.Method == "eth_call" && c.Params[0].(map[string]any)["data"] == "0x275aedd2"+fmt.Sprintf("%064x", q.GasLimit)) || (tc.method == "final estimate" && c.Method == "eth_estimateGas" && c.Params[0].(map[string]any)["gas"] != nil) {
						result = tc.result
					}
					json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
					return
				}
				t.Errorf("unexpected RPC: %s %v", request.Method, request.Params)
				http.Error(w, "unexpected request", 400)
			}))
			defer node.Close()
			now := time.Now().Unix()
			chain, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: node.URL}}, DepositQuotes: &chainassets.DepositQuoteConfig{Version: "http-preview", AsOf: now - 1, ValidUntil: now + 60, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.BaseSepoliaETH, USDPerCoin: q.USDPerETH.String(), EstimatedGas: "0"}}}}, solTestLimit{})
			if err != nil {
				t.Fatal(err)
			}
			defer chain.Close()
			s.ChainAssets = chain
			_, data := call("POST", path, payer, req, tc.status, tc.code)
			if tc.status == 200 {
				var p types.BaseEthWithdrawalPreviewData
				if e := json.Unmarshal(data, &p); e != nil || p.NetEth != q.NetWei.Shift(-18).String() || p.EstimatedFeeEth != q.EstimatedFeeWei.Shift(-18).String() || p.FeeBudgetEth != q.FeeBudgetWei.Shift(-18).String() || p.EstimatedDebitUsd != "4.99" || p.Recipient != q.Recipient || p.TotalUsd != "5.00" || p.ExpiresAt <= time.Now().UnixMilli() {
					t.Fatal(p, e)
				}
				// The original authorized net is fixed. If historical L1 + operator +
				// current execution would exceed its remaining budget by one wei, release for a new quote.
				original := q
				original.FeeBudgetWei = q.EstimatedFeeWei.Sub(decimal.NewFromInt(1))
				original.NetWei = q.NetWei.Add(q.FeeBudgetWei).Sub(original.FeeBudgetWei)
				if _, e := chain.CheckBaseETHWithdrawal(context.Background(), 1, original); !errors.Is(e, chainassets.ErrBaseWithdrawalTermsChanged) {
					t.Fatal("accepted insufficient pre-sign budget", e)
				}

			}
		})
	}
	call("POST", path, payer, map[string]string{"totalUsd": "4.99", "recipient": q.Recipient}, 400, "INVALID_ARGUMENT")
	call("POST", "/v1/user/withdrawals/quote", payer, map[string]string{"assetId": chainassets.BaseSepoliaETH, "recipient": q.Recipient, "totalUsd": "5"}, 503, "SERVICE_UNAVAILABLE")
	var nowHolds, nowOrders int
	if err := s.DB.QueryRow(countHolds).Scan(&nowHolds); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM usd_withdrawal").Scan(&nowOrders); err != nil {
		t.Fatal(err)
	}
	if nowOrders != originalOrderCount || nowHolds != originalHolds {
		t.Fatal("preview changed orders or holds")
	}
}
