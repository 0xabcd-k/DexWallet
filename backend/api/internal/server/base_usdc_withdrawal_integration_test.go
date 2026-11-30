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
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
)

func checkBaseUSDCPreviewHTTP(t *testing.T, s *shared.ServiceContext, payer string, origin *string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	const path = "/v1/user/withdrawals/base-usdc-preview"
	var fixture struct {
		Calls []struct {
			Method string
			Params []any
			Result any
		}
		Observations []struct {
			Quote chainassets.BaseUSDCWithdrawalQuote
		}
	}
	raw, err := os.ReadFile("../../../logic/chainassets/testdata/base-usdc-withdrawal-preview.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Observations) != 2 {
		t.Fatal("missing paired wallet observations")
	}
	q := fixture.Observations[0].Quote
	req := map[string]string{"totalUsd": "0.05", "recipient": q.Recipient}
	*origin = "https://mini.example.test"
	call("POST", path, payer, req, 403, "PERMISSION_DENIED")
	*origin = "https://localhost"
	call("POST", path, payer, req, 503, "SERVICE_UNAVAILABLE")
	cfg := s.Config.Withdrawal
	prior := *cfg
	old := s.ChainAssets
	defer func() { *cfg = prior; s.ChainAssets = old }()
	cfg.EnableBaseUSDCPreview, cfg.BaseETHPreviewTreasury, cfg.MinUSD = true, q.Sender, "0.05"
	var fault atomic.Value
	fault.Store("")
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
			switch c.Method {
			case "eth_getBlockByNumber":
				block := c.Result.(map[string]any)
				result = map[string]any{"hash": block["hash"], "number": block["number"], "baseFeePerGas": block["baseFeePerGas"], "timestamp": fmt.Sprintf("0x%x", time.Now().Add(-time.Second).Unix())}
			case "eth_getBalance":
				if fault.Load() == "treasury ETH" {
					result = "0x0"
				}
			case "eth_call":
				m := c.Params[0].(map[string]any)
				if fault.Load() == "transfer returned false" && m["from"] != nil {
					result = "0x" + strings.Repeat("0", 64)
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
			return
		}
		t.Errorf("unrecorded RPC %s %v", request.Method, request.Params)
		http.Error(w, "unexpected RPC", 400)
	}))
	defer node.Close()
	now := time.Now().Unix()
	chain, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: node.URL}}, DepositQuotes: &chainassets.DepositQuoteConfig{
		Version: "http-usdc", AsOf: now - 1, ValidUntil: now + 60, Assets: []chainassets.DepositQuoteRate{
			{AssetID: baseusdc.AssetID, USDPerCoin: q.USDPerUSDC.String(), EstimatedGas: "0"},
			{AssetID: chainassets.BaseSepoliaETH, USDPerCoin: q.USDPerETH.String(), EstimatedGas: "0"},
		},
	}}, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	s.ChainAssets = chain
	count := func() (int, int) {
		var orders, holds int
		if err := s.DB.QueryRow("SELECT COUNT(*) FROM usd_withdrawal").Scan(&orders); err != nil {
			t.Fatal(err)
		}
		if err := s.DB.QueryRow("SELECT COUNT(*) FROM account_hold").Scan(&holds); err != nil {
			t.Fatal(err)
		}
		return orders, holds
	}
	orders, holds := count()
	for _, o := range fixture.Observations {
		q := o.Quote
		req["recipient"] = q.Recipient
		_, data := call("POST", path, payer, req, 200, "OK")
		var got types.BaseUsdcWithdrawalPreviewData
		if err := json.Unmarshal(data, &got); err != nil || (got.FirstReceiptFeeUsd != "") != (q.Recipient == fixture.Observations[1].Quote.Recipient) || got.Recipient != q.Recipient || got.NetUsdc != q.NetAtoms.Shift(-6).String() || got.UsdPerUsdc != "0.98" || got.UsdPerEth != "2000" || got.EstimatedFeeEth != q.EstimatedFeeWei.Shift(-18).String() || got.FeeBudgetEth != q.FeeBudgetWei.Shift(-18).String() || got.EstimatedDebitUsd != "0.04" || got.ExpiresAt <= time.Now().UnixMilli() {
			t.Fatal(got, err)
		}
	}
	// A changed rate or a budget that cannot cover the original calldata requires new consent.
	for _, change := range []func(*chainassets.BaseUSDCWithdrawalQuote){
		func(q *chainassets.BaseUSDCWithdrawalQuote) { q.USDPerUSDC = decimal.NewFromInt(1) },
		func(q *chainassets.BaseUSDCWithdrawalQuote) { q.USDPerETH = q.USDPerETH.Add(decimal.NewFromInt(1)) },
		func(q *chainassets.BaseUSDCWithdrawalQuote) {
			q.FeeBudgetWei = q.EstimatedFeeWei.Sub(decimal.NewFromInt(1))
		},
	} {
		original := q
		change(&original)
		if _, err := chain.CheckBaseUSDCWithdrawal(context.Background(), 1, original); !errors.Is(err, chainassets.ErrBaseWithdrawalTermsChanged) {
			t.Fatal("changed Base USDC authorization accepted", err)
		}
	}
	fault.Store("treasury ETH")
	call("POST", path, payer, req, 503, "SERVICE_UNAVAILABLE")
	fault.Store("transfer returned false")
	call("POST", path, payer, req, 422, "UNPROCESSABLE")
	fault.Store("")
	req["totalUsd"] = "5"
	call("POST", path, payer, req, 503, "SERVICE_UNAVAILABLE") // USDC inventory too low.
	req["assetId"] = baseusdc.AssetID
	call("POST", "/v1/user/withdrawals/quote", payer, req, 503, "SERVICE_UNAVAILABLE")
	if finalOrders, finalHolds := count(); finalOrders != orders || finalHolds != holds {
		t.Fatal("preview changed ledger state")
	}
}
