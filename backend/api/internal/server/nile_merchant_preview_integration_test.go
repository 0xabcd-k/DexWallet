//go:build integration

package server

import (
	"encoding/json"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
)

func checkMerchantPreviewHTTP(t *testing.T, s *shared.ServiceContext, payer string, payerID int64, origin *string, call orderHTTPCall) {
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
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) SELECT merchant_id,'combined-nile',merchant_name,title,12.51,15,'combined',?,pay_url,'open',UTC_TIMESTAMP(3)+INTERVAL 3 MINUTE FROM merchant_order WHERE share_token=?", nileSplitToken, share)
	exec("INSERT INTO user_account(user_id,kind,balance) VALUES(?,'usd_balance',12.49)", payerID)
	defer exec("DELETE FROM user_account WHERE user_id=? AND kind='usd_balance'", payerID)
	const trxPath = "/v1/user/merchant-checkout/preview-combined-nile-trx"
	splitReq := map[string]string{"shareToken": share, "walletAddress": wallet, "balanceUsd": "12.50", "amountUsd": "1.00", "chainUsd": "1.00", "includeOffer": "true"}
	call("POST", trxPath, payer, splitReq, 422, "UNPROCESSABLE")
	splitReq["shareToken"] = nileSplitToken
	*origin = oldOrigin
	if v := nileSplitCheckout(t, call, payer); v.CombinedNileTrxPreviewAvailable || v.CombinedNileUsdtPreviewAvailable {
		t.Fatal("Nile split outside App")
	}
	*origin = httpapi.TestAppOrigin
	split := nileSplitCheckout(t, call, payer)
	if !split.CombinedNileTrxPreviewAvailable || split.CombinedNileUsdtPreviewAvailable || split.NileTrxPreviewAvailable || order.CombinedNileTrxPreviewAvailable {
		t.Fatal("wrong TRX payment modes")
	}
	call("POST", path, payer, splitReq, 422, "UNPROCESSABLE")
	for _, invalid := range []string{"0", "-1", "12.51", "12.52", "0.001"} {
		splitReq["balanceUsd"] = invalid
		call("POST", trxPath, payer, splitReq, 400, "INVALID_ARGUMENT")
	}
	splitReq["balanceUsd"] = "12.50"

	for _, exhausted := range []bool{false, true} {
		spent.Store(exhausted)
		if exhausted {
			exec("UPDATE user_account SET balance=12.50 WHERE user_id=? AND kind='usd_balance'", payerID)
		}
		_, raw = call("POST", trxPath, payer, splitReq, 200, "OK")
		var v types.MerchantCombinedNileTrxPreviewData
		if err = json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		c := v.Chain
		if v.AmountUsd != "12.51" || v.BalanceUsd != "12.50" || v.InsufficientUsd == exhausted || c.OrderIdx != split.Idx || c.AmountUsd != "0.01" || c.PrincipalTrx != "0.1" || c.WalletAddress != wallet || c.ExpiresAt > split.ExpiresAt || strings.Contains(string(raw), "quoteIdx") {
			t.Fatal("wrong TRX split", v)
		}
		if (c.EstimatedBurnTrx != "0") != exhausted || exhausted && c.EstimatedBurnTrx != c.BurnWithoutBandwidthTrx || !decimal.RequireFromString(c.EstimatedBurnTrx).Add(decimal.RequireFromString("0.1")).Equal(decimal.RequireFromString(c.EstimatedTotalTrx)) {
			t.Fatal("wrong bandwidth fee", c)
		}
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
	if os.Getenv("DEXWALLET_TEST_COMBINED_NILE_PREVIEW") == "1" {
		checkLiveCombinedNilePreview(t, s, payer, call)
	}
	var intact bool
	if err = s.DB.QueryRow("SELECT balance=12.50 AND held_balance=0 FROM user_account WHERE user_id=? AND kind='usd_balance'", payerID).Scan(&intact); err != nil || !intact || nileSplitCheckout(t, call, payer).State != "open" {
		t.Fatal("split preview changed funds or order", err)
	}
	exec("UPDATE merchant_order SET amount_usd=1000000.01 WHERE share_token=?", nileSplitToken)
	splitReq["balanceUsd"] = "1000000"
	call("POST", trxPath, payer, splitReq, 422, "TRANSFER_AMOUNT_LIMIT")
	exec("UPDATE merchant_order SET amount_usd=0.01 WHERE share_token=?", nileSplitToken)
	if nileSplitCheckout(t, call, payer).CombinedNileTrxPreviewAvailable {
		t.Fatal("one cent cannot split")
	}
	exec("UPDATE merchant_order SET amount_usd=12.51,expires_at=UTC_TIMESTAMP(3) WHERE share_token=?", nileSplitToken)
	splitReq["balanceUsd"] = "12.50"
	call("POST", trxPath, payer, splitReq, 422, "UNPROCESSABLE")
	checkTONMerchantPreviewHTTP(t, s, payer, share, closed, order, call)
	checkCombinedTONPreviewHTTP(t, s, payer, payerID, origin, share, call)
	if after := count(); after != before {
		t.Fatalf("preview changed money or quotes: %v => %v", before, after)
	}
	_, raw = call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": share}, 200, "OK")
	var checked types.MerchantCheckoutData
	if err := json.Unmarshal(raw, &checked); err != nil || checked.State != "open" || !checked.BalancePaymentAvailable {
		t.Fatal(checked, err)
	}
}

const nileSplitToken = "e26ad55ffca3678a18c62fae01025211"

func nileSplitCheckout(t *testing.T, call orderHTTPCall, payer string) types.MerchantCheckoutData {
	t.Helper()
	_, raw := call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": nileSplitToken}, 200, "OK")
	var row types.MerchantCheckoutData
	if err := json.Unmarshal(raw, &row); err != nil {
		t.Fatal(err)
	}
	return row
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
		split := nileSplitCheckout(t, call, payer)
		if !split.CombinedNileUsdtPreviewAvailable || split.CombinedNileTrxPreviewAvailable || split.NileUsdtPreviewAvailable || projection.CombinedNileUsdtPreviewAvailable {
			t.Fatal("wrong USDT payment modes")
		}
		const splitPath = "/v1/user/merchant-checkout/preview-combined-nile-usdt"
		splitReq := map[string]string{"shareToken": nileSplitToken, "walletAddress": wallet, "balanceUsd": "0.01", "amountUsd": "0.01", "assetId": "trx"}
		if tc.total == "" {
			call("POST", splitPath, payer, splitReq, 422, "INSUFFICIENT_BALANCE")
			call("POST", path, payer, req, 422, "INSUFFICIENT_BALANCE")
			continue
		}
		_, raw = call("POST", path, payer, req, 200, "OK")
		var q types.MerchantNileUsdtPreviewData
		if err = json.Unmarshal(raw, &q); err != nil || q.OrderIdx != order.Idx || q.AmountUsd != order.AmountUsd || q.PrincipalUsdt != "0.01" || q.UsdPerUsdt != tc.rate || q.UsdPerTrx != "0.3" || q.Contract != chainassets.NileDepositUSDTContract ||
			q.EnergyBurnTrx != tc.energy || q.BandwidthBurnTrx != tc.bandwidth || q.EstimatedBurnTrx != tc.total || q.EnergyLimitTrx != "15" || q.BurnWithoutBandwidthTrx != "0.345" || q.InsufficientTrx != tc.shortTRX || q.ExpiresAt > order.ExpiresAt {
			t.Fatalf("%s: %+v error=%v", tc.name, q, err)
		}
		_, raw = call("POST", splitPath, payer, splitReq, 200, "OK")
		var v types.MerchantCombinedNileUsdtPreviewData
		if err = json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		cst := v.Chain
		if v.AmountUsd != "12.51" || v.BalanceUsd != "0.01" || v.InsufficientUsd || cst.AmountUsd != "12.50" || cst.OrderIdx != split.Idx || cst.Contract != q.Contract || cst.PrincipalUsdt != q.PrincipalUsdt || cst.EstimatedBurnTrx != tc.total || cst.EnergyBurnTrx != tc.energy || cst.BandwidthBurnTrx != tc.bandwidth || cst.InsufficientTrx != tc.shortTRX || cst.ExpiresAt > split.ExpiresAt {
			t.Fatal("wrong USDT split", tc.name, v)
		}
		req["shareToken"] = closed
		call("POST", path, payer, req, 422, "UNPROCESSABLE")
	}
}

// This opt-in read-only probe uses fixed test prices and public Nile wallets.
// No wallet keys, signatures or resource delegations are involved.
func checkLiveCombinedNilePreview(t *testing.T, s *shared.ServiceContext, payer string, call orderHTTPCall) {
	t.Helper()
	const wallet = "TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio"
	const collector = "TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH"
	endpoint := os.Getenv("DEXWALLET_CHAIN_TRON_NILE_RPC_URL")
	if endpoint == "" {
		endpoint = "https://nile.trongrid.io"
	}
	now := time.Now().Unix()
	route := &chainassets.TRONDepositFeeConfig{ResourceOwner: collector, Recipient: collector}
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second,
		Networks: []chainassets.Endpoint{{Network: chainassets.TRONNile, URL: endpoint, TestUSDTContract: chainassets.NileDepositUSDTContract}},
		DepositQuotes: &chainassets.DepositQuoteConfig{Version: "combined-nile", AsOf: now - 1, ValidUntil: now + 120, TRONTRX: route, TRONTestUSDT: route,
			Assets: []chainassets.DepositQuoteRate{
				{AssetID: chainassets.TRONNileTRX, USDPerCoin: "0.30", EstimatedGas: "0"},
				{AssetID: chainassets.NileWithdrawalUSDT, USDPerCoin: "0.98", EstimatedGas: "0"},
			}}}, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	old := s.ChainAssets
	s.ChainAssets = chain
	defer func() { s.ChainAssets = old; chain.Close() }()
	order := nileSplitCheckout(t, call, payer)
	if !order.CombinedNileTrxPreviewAvailable || !order.CombinedNileUsdtPreviewAvailable {
		t.Fatal("expected both split assets")
	}
	req := types.MerchantCombinedNilePreviewRequest{ShareToken: nileSplitToken, WalletAddress: wallet, BalanceUsd: "12.50"}
	const prefix = "/v1/user/merchant-checkout/preview-combined-nile-"
	_, raw := call("POST", prefix+"trx", payer, req, 200, "OK")
	var trx types.MerchantCombinedNileTrxPreviewData
	if err = json.Unmarshal(raw, &trx); err != nil || trx.AmountUsd != order.AmountUsd || trx.BalanceUsd != req.BalanceUsd || trx.InsufficientUsd || trx.Chain.OrderIdx != order.Idx || trx.Chain.AmountUsd != "0.01" || trx.Chain.PrincipalTrx != "0.033334" {
		t.Fatal("live TRX split", trx, err)
	}
	t.Logf("Nile split TRX block=%d principal=%s burn=%s fullBandwidth=%s total=%s insufficient=%v", trx.Chain.ReferenceBlock, trx.Chain.PrincipalTrx, trx.Chain.EstimatedBurnTrx, trx.Chain.BurnWithoutBandwidthTrx, trx.Chain.EstimatedTotalTrx, trx.Chain.InsufficientBalance)
	_, raw = call("POST", prefix+"usdt", payer, req, 200, "OK")
	var usdt types.MerchantCombinedNileUsdtPreviewData
	if err = json.Unmarshal(raw, &usdt); err != nil || usdt.AmountUsd != order.AmountUsd || usdt.BalanceUsd != req.BalanceUsd || usdt.InsufficientUsd || usdt.Chain.OrderIdx != order.Idx || usdt.Chain.AmountUsd != "0.01" || usdt.Chain.PrincipalUsdt != "0.010205" || usdt.Chain.Contract != chainassets.NileDepositUSDTContract {
		t.Fatal("live USDT split", usdt, err)
	}
	q := usdt.Chain
	t.Logf("Nile split USDT block=%d principal=%s energy=%s bandwidth=%s totalBurn=%s fullBandwidth=%s energyLimit=%s insufficientTRX=%v", q.ReferenceBlock, q.PrincipalUsdt, q.EnergyBurnTrx, q.BandwidthBurnTrx, q.EstimatedBurnTrx, q.BurnWithoutBandwidthTrx, q.EnergyLimitTrx, q.InsufficientTrx)
}
