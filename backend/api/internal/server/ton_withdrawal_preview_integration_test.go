//go:build integration

package server

import (
	"context"
	"encoding/json"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	"github.com/shopspring/decimal"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
)

func (wdChannel) PreviewTONWithdrawal(_ context.Context, _ int64, cfg chainassets.TONWithdrawalConfig, recipient, publicKey string, total decimal.Decimal) (chainassets.TONWithdrawalPreview, error) {
	return chainassets.TONWithdrawalPreview{Sender: cfg.Treasury, Recipient: recipient, PublicKey: publicKey, RecipientState: "active", Sent: total.Div(decimal.NewFromInt(1000)).Sub(decimal.New(1, -3)), FeeBudget: decimal.New(1, -3), RecipientFee: decimal.New(3, -9), PlatformFee: decimal.New(387735, -9), USDPerTON: decimal.NewFromInt(1000), RateVersion: "http-ton", RateSource: "test_sheet", ExpiresAt: time.Now().Add(time.Minute)}, nil
}

func checkTONWithdrawalPreviewHTTP(t *testing.T, s *shared.ServiceContext, payer string, origin *string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	cfg := s.Config.Withdrawal
	prev := cfg.TONPreview
	defer func() { cfg.TONPreview = prev }()
	const tonPreview = "/v1/user/withdrawals/ton-preview"
	tonReq := map[string]string{"assetId": chainassets.TONTestnet + ":ton", "recipient": "0:100769e6dae579cfbc5ca1637c88d6c83a6c2195b3e571f1e35f20b45b2fa4d0", "totalUsd": "5.00"}
	*origin = "https://localhost"
	call("POST", tonPreview, payer, tonReq, 503, "SERVICE_UNAVAILABLE")
	cfg.TONPreview = &chainassets.TONWithdrawalConfig{Treasury: "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212", TonAPIURL: "https://testnet.tonapi.io", FeeBudgetNano: 1000000}
	*origin = "https://mini.example.test"
	call("POST", tonPreview, payer, tonReq, 403, "PERMISSION_DENIED")
	*origin = "https://localhost"
	_, tonChannelRaw := call("GET", "/v1/user/withdrawal-channel", payer, nil, 200, "OK")
	var tonChannel types.WithdrawalChannelData
	if json.Unmarshal(tonChannelRaw, &tonChannel) != nil || !tonChannel.TonPreviewEnabled {
		t.Fatal("TON preview unavailable", string(tonChannelRaw))
	}
	call("POST", "/v1/user/withdrawals/quote", payer, tonReq, 503, "SERVICE_UNAVAILABLE")
	cfg.EnableTON = true
	_, rawOrder := call("POST", "/v1/user/withdrawals/quote", payer, tonReq, 200, "OK")
	var order types.WithdrawalData
	if err := json.Unmarshal(rawOrder, &order); err != nil || order.NetQuantity != "0.004" || order.EstimatedGainTon != "0.003999997" || order.EstimatedRecipientFeeTon != "0.000000003" || order.EstimatedDebitUsd != "4.38" || order.FailureFeeRule != withdrawal.TONNativeFeeRule {
		t.Fatal(order, err)
	}
	path := "/v1/user/withdrawals/" + order.Idx
	call("POST", path+"/confirm", payer, nil, 409, "CONFLICT")
	*origin = "https://mini.example.test"
	call("POST", path+"/confirm", payer, map[string]string{"failureFeeRule": withdrawal.TONNativeFeeRule}, 403, "PERMISSION_DENIED")
	*origin = "https://localhost"
	_, rawOrder = call("POST", path+"/confirm", payer, map[string]string{"failureFeeRule": withdrawal.TONNativeFeeRule}, 200, "OK")
	if err := json.Unmarshal(rawOrder, &order); err != nil || order.Status != withdrawal.PendingReview {
		t.Fatal(order, err)
	}
	*origin = "https://mini.example.test"
	call("GET", path, payer, nil, 200, "OK")
	*origin = "https://localhost"
	cfg.EnableTON = false
	call("POST", path+"/cancel", payer, nil, 200, "OK")
	tonReq["totalUsd"] = "4.99"
	call("POST", tonPreview, payer, tonReq, 400, "INVALID_ARGUMENT")

	if os.Getenv("DEXWALLET_TEST_TON_WITHDRAWAL_PREVIEW") != "1" {
		return
	}
	now := time.Now().Unix()
	live, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second,
		Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: cfg.TONPreview.TonAPIURL}},
		DepositQuotes: &chainassets.DepositQuoteConfig{Version: "ton-http-readonly", AsOf: now - 1, ValidUntil: now + 120,
			Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnet + ":ton", USDPerCoin: "1000", EstimatedGas: "0"}}}}, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	orig := s.ChainAssets
	defer func() { s.ChainAssets = orig; live.Close() }()
	s.ChainAssets = live
	snapshot := func() (counts [2]int) {
		t.Helper()
		if err := s.DB.QueryRow("SELECT (SELECT COUNT(*) FROM usd_withdrawal), (SELECT COUNT(*) FROM account_hold)").Scan(&counts[0], &counts[1]); err != nil {
			t.Fatal(err)
		}
		return
	}
	before := snapshot()
	tonReq["totalUsd"] = "11.00"
	_, raw := call("POST", tonPreview, payer, tonReq, 200, "OK")
	var q types.TonWithdrawalPreviewData
	if err := json.Unmarshal(raw, &q); err != nil || q.Recipient != tonReq["recipient"] || q.RecipientState != "active" || q.SentTon != "0.01" || q.UsdPerTon != "1000" || q.RateSource != "test_sheet" || q.ExpiresAt <= time.Now().UnixMilli() || snapshot() != before {
		t.Fatalf("unexpected read-only TON preview: %s (%v)", raw, err)
	}
	t.Logf("App TON preview: sent=%s gain=%s platformFee=%s estimatedDebitUSD=%s", q.SentTon, q.EstimatedGainTon, q.PlatformFeeTon, q.EstimatedDebitUsd)
}
