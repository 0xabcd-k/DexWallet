//go:build integration

package server

import (
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
)

func checkMerchantPreviewHTTP(t *testing.T, s *shared.ServiceContext, payer string, origin *string, call orderHTTPCall) {
	t.Helper()
	const wallet = "TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH"
	const recipient = "TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio"
	const path = "/v1/user/merchant-checkout/preview-nile-trx"
	var spent atomic.Bool
	node := nileTRXPreviewNode(t, &spent)
	defer node.Close()
	now := time.Now().Unix()
	chain, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.TRONNile, URL: node.URL}},
		DepositQuotes: &chainassets.DepositQuoteConfig{Version: "http-nile-merchant", AsOf: now - 1, ValidUntil: now + 120,
			TRONTRX: &chainassets.TRONDepositFeeConfig{ResourceOwner: recipient, Recipient: recipient},
			Assets:  []chainassets.DepositQuoteRate{{AssetID: chainassets.TRONNileTRX, USDPerCoin: "0.10", EstimatedGas: "0"}}}}, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	old, oldOrigin := s.ChainAssets, *origin
	defer func() { s.ChainAssets = old; *origin = oldOrigin }()
	s.ChainAssets = chain
	*origin = httpapi.TestAppOrigin
	var share, closed string
	for no, out := range map[string]*string{"shop-001": &share, "close-test": &closed} {
		if err := s.DB.QueryRow("SELECT share_token FROM merchant_order WHERE order_no=? ORDER BY id LIMIT 1", no).Scan(out); err != nil {
			t.Fatal(err)
		}
	}
	req := map[string]string{"shareToken": share, "walletAddress": wallet, "amountUsd": "0.01"}
	_, raw := call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": share}, 200, "OK")
	var order types.MerchantCheckoutData
	if err := json.Unmarshal(raw, &order); err != nil || !order.NileTrxPreviewAvailable {
		t.Fatalf("order preview availability: %+v %v", order, err)
	}
	count := func() (n [4]int) {
		if err := s.DB.QueryRow("SELECT (SELECT COUNT(*) FROM deposit_quote_confirmation),(SELECT COUNT(*) FROM ledger_voucher),(SELECT COUNT(*) FROM account_hold),(SELECT COUNT(*) FROM merchant_ton_fee_quote)").Scan(&n[0], &n[1], &n[2], &n[3]); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	for _, exhausted := range []bool{false, true} {
		spent.Store(exhausted)
		_, raw = call("POST", path, payer, req, 200, "OK")
		var q types.MerchantNileTrxPreviewData
		if err := json.Unmarshal(raw, &q); err != nil {
			t.Fatal(err)
		}
		fee := decimal.RequireFromString(q.EstimatedBurnTrx)
		full := decimal.RequireFromString(q.BurnWithoutBandwidthTrx)
		if q.OrderIdx != order.Idx || q.AmountUsd != "12.50" || q.WalletAddress != wallet || q.PrincipalTrx != "125" || !q.InsufficientBalance || !full.IsPositive() ||
			(exhausted && !fee.Equal(full)) || (!exhausted && !fee.IsZero()) || !decimal.NewFromInt(125).Add(fee).Equal(decimal.RequireFromString(q.EstimatedTotalTrx)) || q.ExpiresAt > order.ExpiresAt {
			t.Fatalf("merchant preview/exhausted=%v: %+v", exhausted, q)
		}
	}
	req["shareToken"] = closed
	call("POST", path, payer, req, 422, "UNPROCESSABLE")
	checkNileMerchantUSDT(t, s, payer, share, closed, order, call)
	checkTONMerchantPreviewHTTP(t, s, payer, share, closed, order, call)
	if after := count(); after != before {
		t.Fatalf("preview changed money or quotes: %v => %v", before, after)
	}
	_, raw = call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": share}, 200, "OK")
	var checked types.MerchantCheckoutData
	if err := json.Unmarshal(raw, &checked); err != nil || checked.State != "open" || !checked.BalancePaymentAvailable {
		t.Fatal(checked, err)
	}
}

func checkNileMerchantUSDT(t *testing.T, s *shared.ServiceContext, payer, token, closed string, order types.MerchantCheckoutData, call orderHTTPCall) {
	t.Helper()
	const path = "/v1/user/merchant-checkout/preview-nile-usdt"
	const wallet = "TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio"
	const recipient = "TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH"
	prev := s.ChainAssets
	defer func() { s.ChainAssets = prev }()
	for _, tc := range []struct {
		name, rate               string
		resources                map[string]int
		energy, bandwidth, total string
		shortTRX                 bool
	}{
		// The original recorded Transfer event is for 0.01 test USDT.
		{"covered", "1250", nil, "0", "0", "0", false},
		{"partly covered Energy, exhausted bandwidth", "1250", map[string]int{"EnergyLimit": 10000, "freeNetLimit": 600, "freeNetUsed": 600}, "0.465", "0.345", "0.81", true},
		{"insufficient token principal", "0.01", nil, "", "", "", false},
	} {
		url := nileDepositTestEndpoint(t, tc.resources)
		now := time.Now().Unix()
		c, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.TRONNile, URL: url, TestUSDTContract: chainassets.NileDepositUSDTContract}},
			DepositQuotes: &chainassets.DepositQuoteConfig{Version: "merchant-token", AsOf: now - 1, ValidUntil: now + 120,
				TRONTestUSDT: &chainassets.TRONDepositFeeConfig{ResourceOwner: recipient, Recipient: recipient},
				Assets:       []chainassets.DepositQuoteRate{{AssetID: chainassets.TRONNileTRX, USDPerCoin: "0.30", EstimatedGas: "0"}, {AssetID: chainassets.NileWithdrawalUSDT, USDPerCoin: tc.rate, EstimatedGas: "0"}}}}, solTestLimit{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		s.ChainAssets = c
		_, raw := call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": token}, 200, "OK")
		var projection types.MerchantCheckoutData
		if err = json.Unmarshal(raw, &projection); err != nil || !projection.NileUsdtPreviewAvailable || projection.NileTrxPreviewAvailable {
			t.Fatal("wrong Nile assets", projection, err)
		}
		req := map[string]string{"walletAddress": wallet, "shareToken": token, "amountUsd": "1.00"}
		if tc.total == "" {
			call("POST", path, payer, req, 422, "INSUFFICIENT_BALANCE")
			continue
		}
		_, raw = call("POST", path, payer, req, 200, "OK")
		var q types.MerchantNileUsdtPreviewData
		if err = json.Unmarshal(raw, &q); err != nil || q.OrderIdx != order.Idx || q.AmountUsd != order.AmountUsd || q.PrincipalUsdt != "0.01" || q.UsdPerUsdt != tc.rate || q.UsdPerTrx != "0.3" || q.Contract != chainassets.NileDepositUSDTContract ||
			q.EnergyBurnTrx != tc.energy || q.BandwidthBurnTrx != tc.bandwidth || q.EstimatedBurnTrx != tc.total || q.EnergyLimitTrx != "15" || q.BurnWithoutBandwidthTrx != "0.345" || q.InsufficientTrx != tc.shortTRX || q.ExpiresAt > order.ExpiresAt {
			t.Fatalf("%s: %+v error=%v", tc.name, q, err)
		}
		req["shareToken"] = closed
		call("POST", path, payer, req, 422, "UNPROCESSABLE")
	}
}
