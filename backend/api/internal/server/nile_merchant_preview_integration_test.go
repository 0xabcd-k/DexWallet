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

func checkNileMerchantPreviewHTTP(t *testing.T, s *shared.ServiceContext, payer string, origin *string, call orderHTTPCall) {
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
	count := func() (n [3]int) {
		if err := s.DB.QueryRow("SELECT (SELECT COUNT(*) FROM deposit_quote_confirmation),(SELECT COUNT(*) FROM ledger_voucher),(SELECT COUNT(*) FROM account_hold)").Scan(&n[0], &n[1], &n[2]); err != nil {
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
	if after := count(); after != before {
		t.Fatalf("preview changed money or quotes: %v => %v", before, after)
	}
	_, raw = call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": share}, 200, "OK")
	var checked types.MerchantCheckoutData
	if err := json.Unmarshal(raw, &checked); err != nil || checked.State != "open" || !checked.BalancePaymentAvailable {
		t.Fatal(checked, err)
	}
}
