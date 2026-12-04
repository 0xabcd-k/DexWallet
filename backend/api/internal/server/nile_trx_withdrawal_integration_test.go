//go:build integration

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func nileTRXPreviewNode(t *testing.T, exhausted *atomic.Bool) *httptest.Server {
	t.Helper()
	var f struct {
		Genesis, Tariffs, Resources json.RawMessage
		Head                        struct {
			BlockID string
			Header  struct {
				Raw struct{ Number, Timestamp int64 } `json:"raw_data"`
			} `json:"block_header"`
		}
		Accounts map[string]json.RawMessage
	}
	b, err := os.ReadFile("../../../logic/chainassets/testdata/nile-trx-withdrawal-preview.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data struct {
			Address string
			Num     *int64
		}
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Error(err)
			return
		}
		var result any
		switch r.URL.Path {
		case "/wallet/getblockbynum":
			if data.Num == nil || *data.Num != 0 {
				t.Error("unexpected Nile block request")
				return
			}
			result = f.Genesis
		case "/wallet/getnowblock":
			head := f.Head
			head.Header.Raw.Timestamp = time.Now().Add(-time.Second).UnixMilli()
			result = head
		case "/wallet/getaccount":
			a, ok := f.Accounts[data.Address]
			if !ok {
				t.Errorf("unexpected account %s", data.Address)
				return
			}
			result = a
		case "/wallet/getaccountresource":
			result = f.Resources
			if exhausted.Load() {
				result = map[string]int{"freeNetUsed": 600, "freeNetLimit": 600}
			}
		case "/wallet/getchainparameters":
			result = f.Tariffs
		default:
			t.Errorf("unexpected Nile request %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if err := json.NewEncoder(w).Encode(result); err != nil {
			t.Error(err)
		}
	}))
}

func checkNileTRXPreviewHTTP(t *testing.T, s *shared.ServiceContext, payer string, origin *string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	const path = "/v1/user/withdrawals/nile-trx-preview"
	const recipient = "TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio"
	req := map[string]string{"recipient": recipient, "totalUsd": "5.00"}
	*origin = "https://mini.example.test"
	call("POST", path, payer, req, 403, "PERMISSION_DENIED")
	*origin = "https://localhost"
	call("POST", path, payer, req, 503, "SERVICE_UNAVAILABLE")
	var exhausted atomic.Bool
	node := nileTRXPreviewNode(t, &exhausted)
	defer node.Close()
	now := time.Now().Unix()
	c, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.TRONNile, URL: node.URL}},
		DepositQuotes: &chainassets.DepositQuoteConfig{Version: "http-nile", AsOf: now - 1, ValidUntil: now + 120, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.TRONNileTRX, USDPerCoin: "0.30", EstimatedGas: "0"}}}}, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	cfg := s.Config.Withdrawal
	prev, treasury := s.ChainAssets, cfg.NileTRXPreviewTreasury
	defer func() { s.ChainAssets = prev; cfg.NileTRXPreviewTreasury = treasury }()
	s.ChainAssets = c
	cfg.NileTRXPreviewTreasury = "TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH"
	count := func() (counts [2]int) {
		if err := s.DB.QueryRow("SELECT (SELECT COUNT(*) FROM usd_withdrawal), (SELECT COUNT(*) FROM account_hold)").Scan(&counts[0], &counts[1]); err != nil {
			t.Fatal(err)
		}
		return
	}
	before := count()
	_, raw := call("GET", "/v1/user/withdrawal-channel", payer, nil, 200, "OK")
	var channel types.WithdrawalChannelData
	if json.Unmarshal(raw, &channel) != nil || !channel.NileTrxPreviewEnabled {
		t.Fatal("Nile preview not advertised", string(raw))
	}
	for _, covered := range []bool{true, false} {
		exhausted.Store(!covered)
		fee, debit := "0", "4.91"
		if !covered {
			fee, debit = "0.268", "4.99"
		}
		_, raw := call("POST", path, payer, req, 200, "OK")
		var q types.NileTrxWithdrawalPreviewData
		if err := json.Unmarshal(raw, &q); err != nil || q.Recipient != recipient || q.FirstReceiptFeeUsd != "" || q.NetTrx != "16.398666" || q.EstimatedFeeTrx != fee || q.FeeBudgetTrx != "0.268" || q.EstimatedDebitUsd != debit || q.ExpiresAt <= time.Now().UnixMilli() {
			t.Fatal(string(raw), err)
		}
	}
	req["recipient"] = "TPgApMcrhvJRXMsAVEGEV21mNzZWfCKHAi"
	_, raw = call("POST", path, payer, req, 200, "OK")
	var activation types.NileTrxWithdrawalPreviewData
	if err := json.Unmarshal(raw, &activation); err != nil || activation.FirstReceiptFeeUsd == "" || activation.FeeBudgetTrx != "1.1" || activation.EstimatedFeeTrx != "1.1" {
		t.Fatal("wrong activation quote", string(raw), err)
	}
	req["recipient"] = recipient
	req["totalUsd"] = "4.99"
	call("POST", path, payer, req, 400, "INVALID_ARGUMENT")
	req["totalUsd"] = "5.00"
	req["assetId"] = chainassets.TRONNileTRX
	call("POST", "/v1/user/withdrawals/quote", payer, req, 503, "SERVICE_UNAVAILABLE")
	if after := count(); before != after {
		t.Fatalf("orders/holds changed from %v to %v", before, after)
	}

	original, enabled := s.Withdrawals, cfg.EnableNileTRX
	defer func() { s.Withdrawals = original; cfg.EnableNileTRX = enabled }()
	cfg.EnableNileTRX = true
	s.Withdrawals = withdrawal.New(sqlx.NewSqlConnFromDB(s.DB), s.Tx, s.Users, s.Accounts, c, cfg)
	exhausted.Store(false)
	const quote = "/v1/user/withdrawals/quote"
	*origin = "https://mini.example.test"
	call("POST", quote, payer, req, 403, "PERMISSION_DENIED")
	*origin = "https://localhost"
	_, raw = call("GET", "/v1/user/withdrawal-channel", payer, nil, 200, "OK")
	if err := json.Unmarshal(raw, &channel); err != nil || !channel.NileTrxEnabled {
		t.Fatal(string(raw), err)
	}
	_, raw = call("POST", quote, payer, req, 200, "OK")
	var order types.WithdrawalData
	if err := json.Unmarshal(raw, &order); err != nil || order.NetQuantity != "16.398666" || order.EstimatedFeeQuantity != "0" || order.FeeQuantity != "0.268" || order.EstimatedDebitUsd != "4.91" || order.FailureFeeRule != withdrawal.NileTRXFeeRule {
		t.Fatal(string(raw), err)
	}
	orderPath := "/v1/user/withdrawals/" + order.Idx
	call("POST", orderPath+"/confirm", payer, map[string]string{"failureFeeRule": withdrawal.BaseETHFeeRule}, 409, "CONFLICT")
	_, raw = call("POST", orderPath+"/confirm", payer, map[string]string{"failureFeeRule": withdrawal.NileTRXFeeRule}, 200, "OK")
	if err := json.Unmarshal(raw, &order); err != nil || order.Status != withdrawal.PendingReview {
		t.Fatal(string(raw), err)
	}
	call("POST", orderPath+"/cancel", payer, nil, 200, "OK")

	req["assetId"] = chainassets.NileWithdrawalUSDT
	call("POST", quote, payer, req, 503, "SERVICE_UNAVAILABLE")
	savedLimit := cfg.NileUSDTEnergyLimitSun
	defer func() { cfg.NileUSDTEnergyLimitSun = savedLimit }()
	cfg.NileUSDTEnergyLimitSun = 3000000
	cfg.EnableNileTRX = false
	s.Withdrawals = withdrawal.New(sqlx.NewSqlConnFromDB(s.DB), s.Tx, s.Users, s.Accounts, nileUSDTHTTPChannel{}, cfg)
	*origin = "https://mini.example.test"
	call("POST", quote, payer, req, 403, "PERMISSION_DENIED")
	*origin = "https://localhost"
	_, raw = call("GET", "/v1/user/withdrawal-channel", payer, nil, 200, "OK")
	channel = types.WithdrawalChannelData{}
	if json.Unmarshal(raw, &channel) != nil || !channel.NileUsdtEnabled || channel.NileTrxEnabled {
		t.Fatal(string(raw))
	}
	_, raw = call("POST", quote, payer, req, 200, "OK")
	if json.Unmarshal(raw, &order) != nil || order.NetQuantity != "4.078061" || order.FeeQuantity != "3.345" || order.EstimatedEnergyTrx != "1.465" || order.EstimatedBandwidthTrx != "0" || order.GasUsdPerCoin != "0.3" || order.UsdPerCoin != "0.98" || order.FailureFeeRule != withdrawal.NileUSDTFeeRule {
		t.Fatal(string(raw))
	}
	orderPath = "/v1/user/withdrawals/" + order.Idx
	call("POST", orderPath+"/confirm", payer, map[string]string{"failureFeeRule": withdrawal.NileTRXFeeRule}, 409, "CONFLICT")
	_, raw = call("POST", orderPath+"/confirm", payer, map[string]string{"failureFeeRule": withdrawal.NileUSDTFeeRule}, 200, "OK")
	if json.Unmarshal(raw, &order) != nil || order.Status != withdrawal.PendingReview {
		t.Fatal(string(raw))
	}
	call("POST", orderPath+"/cancel", payer, nil, 200, "OK")
}

type nileUSDTHTTPChannel struct{ wdChannel }

func (nileUSDTHTTPChannel) QuoteNileUSDTWithdrawal(context.Context, int64, string, string, decimal.Decimal, int64) (chainassets.WithdrawalTerms, error) {
	return chainassets.WithdrawalTerms{Rate: decimal.RequireFromString("0.98"), GasRate: decimal.RequireFromString("0.30"), NetAtoms: decimal.NewFromInt(4078061), FeeAtoms: decimal.NewFromInt(3345000), EstimatedFeeAtoms: decimal.NewFromInt(1465000), EstimatedEnergySun: 1465000, RateSource: "test_sheet", RateVersion: "nile-http", ExpiresAt: time.Now().Add(time.Minute)}, nil
}
