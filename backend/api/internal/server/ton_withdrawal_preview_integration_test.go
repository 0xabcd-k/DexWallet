//go:build integration

package server

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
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

func (wdChannel) PreviewTONUSDTWithdrawal(_ context.Context, _ int64, cfg chainassets.TONWithdrawalConfig, recipient, key string, _ decimal.Decimal) (chainassets.TONUSDTWithdrawalPreview, error) {
	return chainassets.TONUSDTWithdrawalPreview{Sender: cfg.Treasury, Recipient: recipient, RecipientState: "nonexist", PublicKey: key, FirstReceipt: true,
		NetUSDT: decimal.New(1, -1), Budget: decimal.New(5, -3), NetworkFee: decimal.New(277, -5), AccountFunding: decimal.New(974433, -9),
		USDPerTON: decimal.NewFromInt(10), USDPerUSDT: decimal.NewFromInt(1), RateVersion: "http-test", RateSource: "test_sheet", ExpiresAt: time.Now().Add(time.Minute)}, nil
}

func checkTONUSDTWithdrawalHTTP(t *testing.T, s *shared.ServiceContext, payer string, origin *string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	const path = "/v1/user/withdrawals/ton-usdt-preview"
	const api = "https://testnet.tonapi.io"
	cfg := s.Config.Withdrawal
	saved, min, max := cfg.TONPreview, cfg.MinUSD, cfg.MaxUSD
	defer func() { cfg.TONPreview, cfg.MinUSD, cfg.MaxUSD = saved, min, max }()
	cfg.MinUSD, cfg.MaxUSD = "0.01", "10000"
	cfg.TONPreview = &chainassets.TONWithdrawalConfig{Treasury: "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212", TonAPIURL: api, FeeBudgetNano: 1000000}
	req := map[string]string{"recipient": "0:0a8aa130219132959f7fe5096918597273462b12d12a2c51175844263b285e53", "publicKey": "ad717fcbf82906341200620945abcec7bfb2bb60a3b3da5f2990b5344a680fbe", "totalUsd": "0.15"}
	*origin = "https://localhost"
	call("POST", path, payer, req, 503, "SERVICE_UNAVAILABLE")
	cfg.TONPreview.JettonFeeBudgetNano = 5000000
	*origin = "https://mini.example.test"
	call("POST", path, payer, req, 403, "PERMISSION_DENIED")
	*origin = "https://localhost"
	_, raw := call("GET", "/v1/user/withdrawal-channel", payer, nil, 200, "OK")
	var channel types.WithdrawalChannelData
	if json.Unmarshal(raw, &channel) != nil || !channel.TonUsdtPreviewEnabled {
		t.Fatal("missing test USDT channel")
	}
	req["totalUsd"] = "10000"
	call("POST", path, payer, req, 422, "INSUFFICIENT_BALANCE")
	if os.Getenv("DEXWALLET_TEST_TON_USDT_WITHDRAWAL_PREVIEW") == "1" {
		now := time.Now().Unix()
		assets, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: api, TestUSDTContract: chainassets.TONDepositTestMaster}}, DepositQuotes: &chainassets.DepositQuoteConfig{Version: "jetton-test", AsOf: now - 1, ValidUntil: now + 300, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: "10", EstimatedGas: "0"}, {AssetID: chainassets.TONDepositTestUSDT, USDPerCoin: "1", EstimatedGas: "0"}}}}, solTestLimit{})
		if err != nil {
			t.Fatal(err)
		}
		old := s.ChainAssets
		s.ChainAssets = assets
		oldOrders := s.Withdrawals
		s.Withdrawals = withdrawal.New(sqlx.NewSqlConnFromDB(s.DB), s.Tx, s.Users, s.Accounts, assets, cfg)
		defer func() { s.Withdrawals = oldOrders; s.ChainAssets = old; assets.Close() }()
		snapshot := func() (counts [2]int) {
			t.Helper()
			if err := s.DB.QueryRow("SELECT (SELECT COUNT(*) FROM usd_withdrawal),(SELECT COUNT(*) FROM account_hold)").Scan(&counts[0], &counts[1]); err != nil {
				t.Fatal(err)
			}
			return
		}
		before := snapshot()
		req["totalUsd"] = "0.05"
		call("POST", path, payer, req, 422, "WITHDRAWAL_BUDGET_TOO_LOW")
		req["totalUsd"] = "0.15"
		_, raw = call("POST", path, payer, req, 200, "OK")
		var q types.TonUsdtWithdrawalPreviewData
		if err = json.Unmarshal(raw, &q); err != nil || q.Recipient != req["recipient"] || q.NetUsdt != "0.1" || q.FeeBudgetTon != "0.005" || q.FirstReceipt || snapshot() != before {
			t.Fatal("unexpected USDT quote", string(raw), err)
		}
		t.Logf("App TON USDT read-only quote net=%s fee=%s storage=%s USD=%s", q.NetUsdt, q.NetworkFeeTon, q.AccountFundingTon, q.EstimatedDebitUsd)
	}
	// A fresh W5 owner has neither a deployed wallet nor pre-funded Jetton storage.
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := wallet.AddressFromPubKey(pub, wallet.ConfigV5R1Final{NetworkGlobalID: -3}, 0)
	if err != nil {
		t.Fatal(err)
	}
	req = map[string]string{"assetId": chainassets.TONDepositTestUSDT, "totalUsd": "0.15", "recipient": dst.StringRaw(), "publicKey": hex.EncodeToString(pub)}
	const quote = "/v1/user/withdrawals/quote"
	call("POST", quote, payer, req, 503, "SERVICE_UNAVAILABLE")
	cfg.EnableTONUSDT = true
	defer func() { cfg.EnableTONUSDT = false }()
	req["totalUsd"] = "10000"
	call("POST", quote, payer, req, 422, "INSUFFICIENT_BALANCE")
	req["totalUsd"] = "0.15"
	*origin = "https://mini.example.test"
	call("POST", quote, payer, req, 403, "PERMISSION_DENIED")
	*origin = "https://localhost"
	_, raw = call("POST", quote, payer, req, 200, "OK")
	var order types.WithdrawalData
	if err = json.Unmarshal(raw, &order); err != nil || order.NetQuantity != "0.1" || order.FeeQuantity != "0.005" || order.JettonReceipt != "first" || order.TonRecipientState != "nonexist" || order.StorageFundingRule != withdrawal.TONUSDTSuccessRule || order.FailureFeeRule != withdrawal.TONUSDTFailureRule || order.Recipient != dst.StringRaw() {
		t.Fatal(string(raw), err)
	}
	funding := decimal.RequireFromString(order.EstimatedStorageTon)
	gas := decimal.RequireFromString(order.EstimatedFeeQuantity)
	spent := decimal.New(1, -1).Add(gas.Add(funding).Mul(decimal.NewFromInt(10))).Truncate(2)
	if !funding.IsPositive() || !gas.IsPositive() || order.EstimatedStorageUsd != funding.Mul(decimal.NewFromInt(10)).String() || order.EstimatedDebitUsd != spent.StringFixed(2) {
		t.Fatal("incorrect order estimates", string(raw))
	}
	orderPath := "/v1/user/withdrawals/" + order.Idx
	call("POST", orderPath+"/confirm", payer, nil, 409, "CONFLICT")
	call("POST", orderPath+"/confirm", payer, map[string]string{"failureFeeRule": withdrawal.TONNativeFeeRule, "storageFundingRule": order.StorageFundingRule}, 409, "CONFLICT")
	call("POST", orderPath+"/confirm", payer, map[string]string{"storageFundingRule": order.StorageFundingRule}, 409, "CONFLICT")
	_, raw = call("POST", orderPath+"/confirm", payer, map[string]string{"storageFundingRule": order.StorageFundingRule, "failureFeeRule": order.FailureFeeRule}, 200, "OK")
	if json.Unmarshal(raw, &order) != nil || order.Status != withdrawal.PendingReview {
		t.Fatal(string(raw))
	}
	cfg.EnableTONUSDT = false
	*origin = "https://mini.example.test"
	call("GET", orderPath, payer, nil, 200, "OK")
	*origin = "https://localhost"
	_, raw = call("POST", orderPath+"/cancel", payer, nil, 200, "OK")
	if json.Unmarshal(raw, &order) != nil || order.Status != withdrawal.Cancelled {
		t.Fatal(string(raw))
	}
	t.Logf("USDT first receipt order: net %s USDT, network %s TON, storage %s TON, estimate $%s; $%s held then released", order.NetQuantity, gas, funding, order.EstimatedDebitUsd, order.TotalUsd)
}
