//go:build integration

package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
)

func checkTONMerchantPreviewHTTP(t *testing.T, s *shared.ServiceContext, payer, token, closed string, order types.MerchantCheckoutData, call orderHTTPCall) {
	t.Helper()
	const path = "/v1/user/merchant-checkout/preview-ton"
	const jettonPath = path + "-usdt"
	const wallet = "0:a393a594688a53f6138d88f3447a8991093cc387f0463d0acd955289fadbef7a"
	const treasury = "0:100769e6dae579cfbc5ca1637c88d6c83a6c2195b3e571f1e35f20b45b2fa4d0"
	req := map[string]string{"shareToken": token, "walletAddress": wallet, "amountUsd": "0.01"}
	call("POST", path, payer, req, 422, "UNPROCESSABLE") // Only the Nile routes are configured.
	call("POST", jettonPath, payer, req, 422, "UNPROCESSABLE")
	offline := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer offline.Close()
	url := offline.URL
	live := os.Getenv("DEXWALLET_TEST_TON_MERCHANT_PREVIEW") == "1"
	tokenLive := os.Getenv("DEXWALLET_TEST_TON_MERCHANT_USDT_PREVIEW") == "1"
	if live || tokenLive {
		url = os.Getenv("DEXWALLET_TEST_TON_EMULATOR")
		if url == "" {
			url = "https://testnet.tonapi.io"
		}
	}
	now := time.Now().Unix()
	c, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: url, TestUSDTContract: chainassets.TONDepositTestMaster}},
		DepositQuotes: &chainassets.DepositQuoteConfig{Version: "ton-order", AsOf: now - 1, ValidUntil: now + 180,
			TONTestUSDT: &chainassets.TONDepositFeeConfig{PlatformWallet: treasury, TonAPIURL: url},
			TONNative:   &chainassets.TONDepositFeeConfig{PlatformWallet: treasury, TonAPIURL: url},
			Assets:      []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: "1250", EstimatedGas: "0.001"}, {AssetID: chainassets.TONDepositTestUSDT, USDPerCoin: "625", EstimatedGas: "0.001"}}}}, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	prior := s.ChainAssets
	defer func() { s.ChainAssets = prior }()
	s.ChainAssets = c
	_, raw := call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": token}, 200, "OK")
	var checkout types.MerchantCheckoutData
	if err = json.Unmarshal(raw, &checkout); err != nil || !checkout.TonUsdtPreviewAvailable || !checkout.TonPreviewAvailable || checkout.NileTrxPreviewAvailable {
		t.Fatal(checkout, err)
	}
	req["shareToken"] = closed
	call("POST", path, payer, req, 422, "UNPROCESSABLE")
	call("POST", jettonPath, payer, req, 422, "UNPROCESSABLE")
	req["shareToken"] = token
	if tokenLive {
		for _, change := range []bool{false, true} {
			jettonReq := map[string]any{"shareToken": token, "walletAddress": wallet, "amountUsd": "0.01", "includeChangeEstimate": change}
			_, raw = call("POST", jettonPath, payer, jettonReq, 200, "OK")
			var q types.MerchantTonUsdtPreviewData
			if err = json.Unmarshal(raw, &q); err != nil || q.OrderIdx != order.Idx || q.Master != chainassets.TONDepositTestMaster || q.WalletAddress != wallet || q.AmountUsd != order.AmountUsd || q.PrincipalUsdt != "0.02" || q.ExpiresAt > order.ExpiresAt {
				t.Fatal(q, err)
			}
			if change {
				network := decimal.RequireFromString(q.ChangeNetworkTon)
				if !network.IsPositive() || !network.Mul(decimal.RequireFromString(q.UsdPerTon)).Equal(decimal.RequireFromString(q.ChangeNetworkUsd)) || decimal.RequireFromString(q.ChangeReserveTon).IsNegative() {
					t.Fatal("invalid change estimate", q)
				}
			} else if q.ChangeNetworkTon != "" || q.ChangeNetworkUsd != "" || q.ChangeReserveTon != "" {
				t.Fatal("unexpected return estimate", q)
			}
			t.Logf("fixed merchant order USDT preview: %+v", q)
		}
	} else if !live {
		call("POST", jettonPath, payer, req, 503, "SERVICE_UNAVAILABLE")
	}
	if !live {
		if !tokenLive {
			call("POST", path, payer, req, 503, "SERVICE_UNAVAILABLE")
		}
		return
	}
	for range 2 {
		_, raw = call("POST", path, payer, req, 200, "OK")
		var q types.MerchantTonPreviewData
		if err = json.Unmarshal(raw, &q); err != nil || q.OrderIdx != order.Idx || q.WalletAddress != wallet || q.AmountUsd != "12.50" || q.PrincipalTon != "0.01" || q.ExpiresAt > order.ExpiresAt {
			t.Fatal(q, err)
		}
		gas := decimal.RequireFromString(q.GasBudgetTon)
		if !gas.Add(decimal.RequireFromString(q.PrincipalTon)).Equal(decimal.RequireFromString(q.TotalTon)) || q.FailureBudgetUsd != gas.Mul(decimal.NewFromInt(1250)).Truncate(2).StringFixed(2) {
			t.Fatal(q)
		}
		t.Logf("TON App checkout: %s amount=%s USD principal=%s TON gas=%s TON budget=%s TON total=%s TON failure cap=%s USD", q.OrderIdx, q.AmountUsd, q.PrincipalTon, q.SimulatedGasTon, q.GasBudgetTon, q.TotalTon, q.FailureBudgetUsd)
	}
}
