//go:build integration

package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
)

func checkTONMerchantPreviewHTTP(t *testing.T, s *shared.ServiceContext, payer, token, closed string, order types.MerchantCheckoutData, call orderHTTPCall) {
	t.Helper()
	const path = "/v1/user/merchant-checkout/preview-ton"
	const jettonPath = path + "-usdt"
	const wallet, treasury = tonPreviewWallet, tonPreviewTreasury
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

const (
	tonPreviewWallet   = "0:a393a594688a53f6138d88f3447a8991093cc387f0463d0acd955289fadbef7a"
	tonPreviewTreasury = "0:100769e6dae579cfbc5ca1637c88d6c83a6c2195b3e571f1e35f20b45b2fa4d0"
)

func checkCombinedTONPreviewHTTP(t *testing.T, s *shared.ServiceContext, payer string, payerID int64, origin *string, single string, call orderHTTPCall) {
	t.Helper()
	const path = "/v1/user/merchant-checkout/preview-combined-ton"
	const token = "50fb38f8443997bb59ca5b381844def9"
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) SELECT merchant_id,'combined-ton',merchant_name,title,12.51,15,'combined',?,pay_url,'open',UTC_TIMESTAMP(3)+INTERVAL 3 MINUTE FROM merchant_order WHERE share_token=?", token, single)
	req := map[string]any{"shareToken": token, "walletAddress": tonPreviewWallet, "balanceUsd": "3.00", "amountUsd": "0.01", "chainUsd": "0.01", "includeFeeOffer": true}
	call("POST", path, payer, req, 422, "UNPROCESSABLE") // Only Nile is configured.
	live := os.Getenv("DEXWALLET_TEST_COMBINED_TON_PREVIEW") == "1"
	var url string
	if live {
		url = os.Getenv("DEXWALLET_TEST_TON_EMULATOR")
		if url == "" {
			url = "https://testnet.tonapi.io"
		}
	} else {
		offline := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
		defer offline.Close()
		url = offline.URL
	}
	now := time.Now().Unix()
	c, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: url}},
		DepositQuotes: &chainassets.DepositQuoteConfig{Version: "combined-ton", AsOf: now - 1, ValidUntil: now + 180,
			TONNative: &chainassets.TONDepositFeeConfig{PlatformWallet: tonPreviewTreasury, TonAPIURL: url},
			Assets:    []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: "1200", EstimatedGas: "0.001"}}}}, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	prior, app := s.ChainAssets, *origin
	defer func() { s.ChainAssets = prior; *origin = app; c.Close() }()
	s.ChainAssets = c
	checkout := func() types.MerchantCheckoutData {
		t.Helper()
		_, data := call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": token}, 200, "OK")
		var row types.MerchantCheckoutData
		if err := json.Unmarshal(data, &row); err != nil {
			t.Fatal(err)
		}
		return row
	}
	*origin = ""
	if checkout().CombinedTonPreviewAvailable {
		t.Fatal("TON split outside app")
	}
	*origin = httpapi.TestAppOrigin
	row := checkout()
	if !row.CombinedTonPreviewAvailable || row.CombinedTonUsdtPreviewAvailable || row.TonPreviewAvailable || row.TonUsdtPreviewAvailable || row.CombinedNileTrxPreviewAvailable {
		t.Fatal("wrong TON checkout options", row)
	}
	req["shareToken"] = single
	call("POST", path, payer, req, 422, "UNPROCESSABLE")
	req["shareToken"] = token
	for _, invalid := range []string{"0", "0.001", "12.51", "12.52"} {
		req["balanceUsd"] = invalid
		call("POST", path, payer, req, 400, "INVALID_ARGUMENT")
	}
	req["balanceUsd"] = "3.00"
	req["walletAddress"] = tonPreviewTreasury
	call("POST", path, payer, req, 400, "INVALID_ARGUMENT")
	req["walletAddress"] = tonPreviewWallet
	if !live {
		call("POST", path, payer, req, 503, "SERVICE_UNAVAILABLE")
	} else {
		for i, tc := range []struct {
			balance, chain, principal string
			insufficient              bool
		}{
			{"3.00", "9.51", "0.007925", false},
			{"12.50", "0.01", "0.000008334", true},
		} {
			// Each live estimate makes several calls against the same public quota.
			if i > 0 && url == "https://testnet.tonapi.io" {
				time.Sleep(10 * time.Second)
			}
			req["balanceUsd"] = tc.balance
			_, data := call("POST", path, payer, req, 200, "OK")
			var q types.MerchantCombinedTonPreviewData
			if err := json.Unmarshal(data, &q); err != nil {
				t.Fatal(err)
			}
			if q.OrderIdx != row.Idx || q.AmountUsd != "12.51" || q.WalletAddress != tonPreviewWallet || q.BalanceUsd != tc.balance || q.ChainUsd != tc.chain || q.UsdPerTon != "1200" || q.PrincipalTon != tc.principal || q.ExpiresAt > row.ExpiresAt || q.ExpiresAt <= time.Now().UnixMilli() || strings.Contains(string(data), "quoteIdx") || strings.Contains(string(data), "tonAuthorizationHash") {
				t.Fatal("wrong TON split", q)
			}
			amount := decimal.RequireFromString
			rate := amount(q.UsdPerTon)
			gas, change := amount(q.GasBudgetTon), amount(q.ChangeBudgetTon)
			failureUSD, changeUSD := gas.Mul(rate).Truncate(2), change.Mul(rate).Truncate(2)
			if !change.IsPositive() || !amount(q.SimulatedGasTon).IsPositive() || gas.LessThan(amount(q.SimulatedGasTon)) || !gas.Add(amount(tc.principal)).Equal(amount(q.TotalTon)) ||
				q.FailureBudgetUsd != failureUSD.StringFixed(2) || q.ChangeBudgetUsd != changeUSD.StringFixed(2) || q.RequiredUsd != amount(tc.balance).Add(failureUSD).Add(changeUSD).StringFixed(2) || q.InsufficientUsd != tc.insufficient {
				t.Fatal("invalid TON costs", q)
			}
			t.Logf("TON split preview: %+v", q)
		}
	}
	checkCombinedTONUSDTPreviewHTTP(t, s, payer, origin, token, single, checkout, call)
	var intact bool
	if err = s.DB.QueryRow("SELECT balance=12.50 AND held_balance=0 FROM user_account WHERE user_id=? AND kind='usd_balance'", payerID).Scan(&intact); err != nil || !intact || checkout().State != "open" {
		t.Fatal("TON estimate changed funds or order", err)
	}
	exec("UPDATE merchant_order SET amount_usd=1000000.01 WHERE share_token=?", token)
	req["balanceUsd"] = "1000000"
	call("POST", path, payer, req, 422, "TRANSFER_AMOUNT_LIMIT")
	exec("UPDATE merchant_order SET amount_usd=0.01 WHERE share_token=?", token)
	if checkout().CombinedTonPreviewAvailable {
		t.Fatal("one cent cannot split")
	}
	exec("UPDATE merchant_order SET amount_usd=12.51,expires_at=UTC_TIMESTAMP(3) WHERE share_token=?", token)
	req["balanceUsd"] = "3.00"
	call("POST", path, payer, req, 422, "UNPROCESSABLE")
}

func checkCombinedTONUSDTPreviewHTTP(t *testing.T, s *shared.ServiceContext, payer string, origin *string, token, single string, checkout func() types.MerchantCheckoutData, call orderHTTPCall) {
	t.Helper()
	const path = "/v1/user/merchant-checkout/preview-combined-ton-usdt"
	req := map[string]any{"shareToken": token, "walletAddress": tonPreviewWallet, "balanceUsd": "3.00", "amountUsd": "0.01", "chainUsd": "0.01", "includeFeeOffer": true}
	call("POST", path, payer, req, 422, "UNPROCESSABLE") // Native TON alone cannot price USDT.
	live := os.Getenv("DEXWALLET_TEST_COMBINED_TON_USDT_PREVIEW") == "1"
	var url string
	if live {
		url = os.Getenv("DEXWALLET_TEST_TON_EMULATOR")
		if url == "" {
			url = "https://testnet.tonapi.io"
		}
	} else {
		offline := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
		defer offline.Close()
		url = offline.URL
	}
	now := time.Now().Unix()
	// Enable single-asset execution, but no native TON route. The split must remain read-only.
	cfg := chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: url, TestUSDTContract: chainassets.TONDepositTestMaster}},
		DepositQuotes: &chainassets.DepositQuoteConfig{Version: "combined-ton-usdt", AsOf: now - 1, ValidUntil: now + 180,
			TONTestUSDTExecution: true, TONMerchantUSDTExecution: true,
			TONTestUSDT: &chainassets.TONDepositFeeConfig{PlatformWallet: tonPreviewTreasury, TonAPIURL: url},
			Assets:      []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: "625", EstimatedGas: "0.001"}, {AssetID: chainassets.TONDepositTestUSDT, USDPerCoin: "610", EstimatedGas: "0.001"}}}}
	c, err := chainassets.New(cfg, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	prior, app := s.ChainAssets, *origin
	defer func() { s.ChainAssets = prior; *origin = app; c.Close() }()
	s.ChainAssets = c
	*origin = ""
	if checkout().CombinedTonUsdtPreviewAvailable {
		t.Fatal("TON USDT split outside App")
	}
	*origin = httpapi.TestAppOrigin
	row := checkout()
	if !row.CombinedTonUsdtPreviewAvailable || row.CombinedTonUsdtPaymentAvailable || row.CombinedTonPreviewAvailable || row.CombinedTonPaymentAvailable || row.TonUsdtPreviewAvailable {
		t.Fatal("wrong TON USDT split routes", row)
	}
	const offerPath = "/v1/user/merchant-checkout/offer-combined-ton-usdt"
	call("POST", offerPath, payer, req, 422, "UNPROCESSABLE")
	cfg.DepositQuotes.TONCombinedUSDTExecution = true
	enabled, err := chainassets.New(cfg, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	defer enabled.Close()
	s.ChainAssets = enabled
	if !checkout().CombinedTonUsdtPaymentAvailable {
		t.Fatal("missing USDT payment route")
	}
	req["shareToken"] = single
	call("POST", offerPath, payer, req, 422, "UNPROCESSABLE")
	call("POST", path, payer, req, 422, "UNPROCESSABLE")
	req["shareToken"] = token
	for _, share := range []string{"0", "0.001", "12.51"} {
		req["balanceUsd"] = share
		call("POST", path, payer, req, 400, "INVALID_ARGUMENT")
	}
	req["balanceUsd"] = "3.00"
	req["walletAddress"] = tonPreviewTreasury
	call("POST", path, payer, req, 400, "INVALID_ARGUMENT")
	req["walletAddress"] = tonPreviewWallet
	if !live {
		call("POST", path, payer, req, 503, "SERVICE_UNAVAILABLE")
		call("POST", offerPath, payer, req, 503, "SERVICE_UNAVAILABLE")
	} else {
		for i, tc := range []struct {
			balance, chain, principal string
			insufficient              bool
		}{
			{"3.00", "9.51", "0.015591", false}, {"12.50", "0.01", "0.000017", true},
		} {
			if i > 0 && url == "https://testnet.tonapi.io" {
				time.Sleep(10 * time.Second)
			}
			req["balanceUsd"] = tc.balance
			_, data := call("POST", path, payer, req, 200, "OK")
			var q types.MerchantCombinedTonUsdtPreviewData
			if err = json.Unmarshal(data, &q); err != nil {
				t.Fatal(err)
			}
			if q.OrderIdx != row.Idx || q.AmountUsd != "12.51" || q.WalletAddress != tonPreviewWallet || q.Master != chainassets.TONDepositTestMaster ||
				q.BalanceUsd != tc.balance || q.ChainUsd != tc.chain || q.PrincipalUsdt != tc.principal || q.UsdPerUsdt != "610" || q.UsdPerTon != "625" ||
				q.ExpiresAt > row.ExpiresAt || q.ExpiresAt <= time.Now().UnixMilli() || strings.Contains(string(data), "quoteIdx") || strings.Contains(string(data), "tonAuthorizationHash") {
				t.Fatal("wrong USDT split", q)
			}
			dec := decimal.RequireFromString
			rate := dec(q.UsdPerTon)
			gas, paid := dec(q.GasBudgetTon), dec(q.WalletPaidTon)
			unpaid := gas.Sub(paid).Mul(rate)
			fee, _ := unpaid.QuoRem(dec(q.UsdPerUsdt), 6)
			network, reserve := dec(q.ChangeNetworkTon), dec(q.ChangeReserveTon)
			failureUSD, changeUSD := unpaid.Truncate(2), network.Add(reserve).Mul(rate).Truncate(2)
			if !dec(q.SimulatedGasTon).IsPositive() || gas.LessThan(dec(q.SimulatedGasTon)) || paid.IsNegative() || paid.GreaterThan(gas) || !fee.Equal(dec(q.FeeBudgetUsdt)) ||
				!dec(q.TotalUsdt).Equal(fee.Add(dec(q.PrincipalUsdt))) || !network.IsPositive() || reserve.IsNegative() || !network.Mul(rate).Equal(dec(q.ChangeNetworkUsd)) ||
				q.FailureBudgetUsd != failureUSD.StringFixed(2) || q.ChangeBudgetUsd != changeUSD.StringFixed(2) || q.RequiredUsd != dec(tc.balance).Add(failureUSD).Add(changeUSD).StringFixed(2) || q.InsufficientUsd != tc.insufficient {
				t.Fatal("wrong USDT split costs", q)
			}
			t.Logf("TON USDT split preview: %s", data)
		}
	}
	if _, err = s.DB.Exec("UPDATE merchant_order SET amount_usd=1000000.01 WHERE share_token=?", token); err != nil {
		t.Fatal(err)
	}
	req["balanceUsd"] = "1000000"
	call("POST", path, payer, req, 422, "TRANSFER_AMOUNT_LIMIT")
	if _, err = s.DB.Exec("UPDATE merchant_order SET amount_usd=12.51 WHERE share_token=?", token); err != nil {
		t.Fatal(err)
	}
}
