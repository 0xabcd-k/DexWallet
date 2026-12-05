//go:build integration

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/marketdata"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type exchangeTransport func(*http.Request) (*http.Response, error)

func (f exchangeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func checkMarketRatesHTTP(t *testing.T, s *shared.ServiceContext, token, central, rpcURL string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	ctx := context.Background()
	store := marketdata.NewStore(s.Redis, s.Namespace)
	if err := testRun.Record("redis", store.Key()); err != nil {
		t.Fatal(err)
	}
	id := chainassets.BaseSepolia + ":usdc"
	q := chainassets.DepositQuoteConfig{Version: "market-http", Market: &chainassets.DepositMarketConfig{Source: marketdata.Kraken, MaxAge: time.Minute}, Assets: []chainassets.DepositQuoteRate{
		{AssetID: chainassets.BaseSepoliaETH, EstimatedGas: "0"}, {AssetID: id, EstimatedGas: "0.0001"},
	}}
	q.BaseETH = &chainassets.BaseDepositFeeConfig{FeePayer: baseFeePayer, Recipient: baseFeePayer}
	networks := []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: rpcURL}}
	const nileOwner = "TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH"
	const nileToken = "TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn"
	q.TRONTRX = &chainassets.TRONDepositFeeConfig{ResourceOwner: nileOwner, Recipient: nileOwner}
	q.TRONTestUSDT = q.TRONTRX
	q.TRONTRXExecution = true
	q.TRONTestUSDTExecution = true
	q.Assets = append(q.Assets, chainassets.DepositQuoteRate{AssetID: chainassets.TRONNileTRX, EstimatedGas: "0.1"}, chainassets.DepositQuoteRate{AssetID: chainassets.NileUSDT(nileToken).ID, EstimatedGas: "0.1"})
	networks = append(networks, chainassets.Endpoint{Network: chainassets.TRONNile, URL: nileDepositTestEndpoint(t, nil), TestUSDTContract: nileToken})
	service, err := chainassets.NewWithMarketRates(chainassets.Config{DepositQuotes: &q, Networks: networks}, chainassets.NewRedisLimiter(s.Redis, s.Namespace+":market", 1), store)
	if err != nil {
		t.Fatal(err)
	}
	old := s.ChainAssets
	s.ChainAssets = service
	defer func() { s.ChainAssets = old; service.Close() }()
	const path = "/v1/user/deposit-quotes/preview"
	in := types.DepositQuoteRequest{AssetId: id, TargetUsd: "10"}
	call("POST", path, token, in, 503, "SERVICE_UNAVAILABLE")
	observed := time.Now().UTC().Add(-2 * time.Minute)
	failUSDC := false
	client := &http.Client{Transport: exchangeTransport(func(r *http.Request) (*http.Response, error) {
		pair := r.URL.Query().Get("symbol")
		symbol := strings.TrimSuffix(pair, "/USD")
		if symbol == "USDC" && failUSDC {
			return nil, fmt.Errorf("exchange temporarily unavailable")
		}
		price := "1"
		switch symbol {
		case "TRX":
			price = "10"
		case "ETH":
			price = "2000"
		case "USDC":
			price = "0.98"
		}
		raw, _ := json.Marshal(map[string]any{"error": []string{}, "result": map[string]any{"trades": []any{map[string]string{
			"symbol": pair, "base_asset": symbol, "quote_asset": "USD", "trade_id": observed.Format(time.RFC3339Nano) + symbol, "trade_ts": observed.Format(time.RFC3339Nano), "price": price,
		}}}})
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(raw)), Header: make(http.Header)}, nil
	})}
	if err = store.Refresh(ctx, client); err != nil {
		t.Fatal(err)
	}
	call("POST", path, token, in, 503, "SERVICE_UNAVAILABLE") // Old trades just fetched are still old.
	observed = time.Now().UTC().Add(-2 * time.Second)
	if err = store.Refresh(ctx, client); err != nil {
		t.Fatal(err)
	}
	read := func() types.DepositQuoteData {
		t.Helper()
		_, raw := call("POST", path, token, in, 200, "OK")
		var got types.DepositQuoteData
		if err := json.Unmarshal(raw, &got); err != nil || got.RateSource != marketdata.Kraken || got.UsdPerCoin != "0.98" || got.PayQuantity != "10.408164" || got.NetUsd != "10.00" || got.CanSubmit {
			t.Fatal(got, err)
		}
		return got
	}
	first := read()
	eth := types.DepositQuoteRequest{AssetId: chainassets.BaseSepoliaETH, TargetUsd: "0.01", WalletAddress: baseFeeWallet}
	_, walletRaw := call("POST", path, token, eth, 200, "OK")
	var wallet types.DepositQuoteData
	if err := json.Unmarshal(walletRaw, &wallet); err != nil || wallet.FeeBlockHash != baseFeeHash || wallet.WalletAddress != eth.WalletAddress || wallet.MessageSha256 != "" || !wallet.WalletFeePreview || wallet.CanSubmit || wallet.NetUsd != "0.01" || wallet.PayQuantity != "0.000007350040469134" || wallet.RateSource != marketdata.Kraken {
		t.Fatal(wallet, err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(walletRaw, &fields); err != nil || fields["delegatedBandwidth"] != nil {
		t.Fatal("unexpected bandwidth on Base quote", err)
	}
	trx := types.DepositQuoteRequest{AssetId: chainassets.TRONNileTRX, TargetUsd: "0.01", WalletAddress: "TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio"}
	_, trxRaw := call("POST", path, token, trx, 200, "OK")
	var nile types.DepositQuoteData
	if err := json.Unmarshal(trxRaw, &nile); err != nil || nile.DelegatedBandwidth != 266 || nile.EstimatedGas != "0" || nile.GasUsd != "0" || nile.PayQuantity != "0.001" || nile.NetUsd != "0.01" || nile.WalletAddress != trx.WalletAddress || len(nile.MessageSha256) != 64 || nile.RateSource != marketdata.Kraken || nile.CanSubmit {
		t.Fatal(nile, err)
	}
	if !nile.FeeFundingPending || nile.QuoteIdx != "" || nile.TronRefBlock != "" || nile.TronResourceOwner != "" {
		t.Fatal("indicative TRX quote offered signing terms", nile)
	}
	// Exercise recovery of a confirmation saved by business 72. New TRON
	// previews never insert these rows while their fee source is pending.
	_, payer, err := s.Tokens.Parse(token)
	if err != nil {
		t.Fatal(err)
	}
	historical := func(asset string) string {
		t.Helper()
		data, err := os.ReadFile("../../../logic/chainreceipt/testdata/tron-" + asset + "-self-deposit.json")
		if err != nil {
			t.Fatal(err)
		}
		var proof struct{ Quote json.RawMessage }
		if err := json.Unmarshal(data, &proof); err != nil {
			t.Fatal(err)
		}
		var q chainassets.DepositPreview
		if err := json.Unmarshal(proof.Quote, &q); err != nil {
			t.Fatal(err)
		}
		if _, err = s.DB.Exec("INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,?,?,?,?)", q.QuoteIdx, payer, string(proof.Quote), time.UnixMilli(q.ExpiresAt), time.UnixMilli(q.QuotedAt)); err != nil {
			t.Fatal(err)
		}
		return q.QuoteIdx
	}
	nile.QuoteIdx = historical("trx")
	oldOrders := s.TronDepositOrders
	s.TronDepositOrders = deposit.NewTronOrders(sqlx.NewSqlConnFromDB(s.DB), s.DepositConfirmations, s.Users, s.Tx, service)
	defer func() { s.TronDepositOrders = oldOrders }()
	call("POST", "/v1/user/deposit-quotes/confirm", token, types.DepositQuoteConfirmRequest{QuoteIdx: nile.QuoteIdx}, 200, "OK")
	lookup := "/v1/user/tron-deposit-orders/" + nile.QuoteIdx
	call("GET", lookup, "", nil, 401, "UNAUTHENTICATED")
	_, pending := call("GET", lookup, central, nil, 200, "OK")
	var order types.TronDepositOrderData
	if err := json.Unmarshal(pending, &order); err != nil || order.State != deposit.TronExpired || order.TxId != "" || order.QuoteIdx != nile.QuoteIdx {
		t.Fatal("unsigned order", order, err)
	}
	call("POST", "/v1/user/tron-deposit-orders/authorize", token, types.TronDepositAuthorizeRequest{QuoteIdx: nile.QuoteIdx, UserSignature: strings.Repeat("0", 130), OrderSignature: strings.Repeat("0", 130)}, 400, "INVALID_ARGUMENT")
	usdt := trx
	usdt.AssetId = chainassets.NileUSDT(nileToken).ID
	_, usdtRaw := call("POST", path, token, usdt, 200, "OK")
	var estimate types.DepositQuoteData
	if err := json.Unmarshal(usdtRaw, &estimate); err != nil || !estimate.FeeFundingPending || estimate.QuoteIdx != "" || estimate.TronRefBlock != "" || estimate.TronRecipient != "" || estimate.AssetId != usdt.AssetId || estimate.WalletAddress != usdt.WalletAddress || estimate.DelegatedEnergy != 14650 || estimate.DelegatedBandwidth != 345 || estimate.EstimatedGas != "0" || estimate.GasUsd != "0" || estimate.PayQuantity != "0.01" || estimate.NetUsd != "0.01" || estimate.CanSubmit || len(estimate.MessageSha256) != 64 || estimate.RateSource != marketdata.Kraken {
		t.Fatal(estimate, err)
	}
	estimate.QuoteIdx = historical("usdt")
	call("POST", "/v1/user/deposit-quotes/confirm", token, types.DepositQuoteConfirmRequest{QuoteIdx: estimate.QuoteIdx}, 200, "OK")
	_, pending = call("GET", "/v1/user/tron-deposit-orders/"+estimate.QuoteIdx, central, nil, 200, "OK")
	if err := json.Unmarshal(pending, &order); err != nil || order.AssetId != usdt.AssetId || order.State != deposit.TronExpired {
		t.Fatal("unsigned USDT order", order, err)
	}
	_, raw := call("GET", "/v1/user/chain-assets", token, nil, 200, "OK")
	var catalog types.ChainAssetCatalogData
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, n := range catalog.Networks {
		for _, a := range n.Assets {
			if a.Id == id {
				listed = a.DepositPreview
			}
		}
	}
	if !listed {
		t.Fatal("live-priced asset missing from catalog")
	}
	observed = observed.Add(-time.Minute)
	failUSDC = true
	if err = store.Refresh(ctx, client); err == nil {
		t.Fatal("missing upstream error")
	}
	after := read()
	if after.RateVersion != first.RateVersion || after.AsOf != first.AsOf {
		t.Fatal("failed or delayed updates changed the current exchange observation", first, after)
	}
}

// Replay only the observed read-only node calls and update the head time for today's request.
func nileDepositTestEndpoint(t *testing.T, resources map[string]int) string {
	t.Helper()
	type nodeCall struct {
		Path           string
		Params, Result map[string]any
	}
	var calls []nodeCall
	for _, name := range []string{"tron-usdt-deposit-resources", "tron-trx-deposit-bandwidth"} {
		data, err := os.ReadFile("../../../logic/chainassets/testdata/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var capture struct{ Calls []nodeCall }
		if err = json.Unmarshal(data, &capture); err != nil {
			t.Fatal(err)
		}
		for _, c := range capture.Calls {
			if c.Path == "/wallet/getchainparameters" {
				// The deposit fixture only stored Energy parameters. Model the
				// sampled 1,000 sun per bandwidth point for merchant previews.
				params := c.Result["chainParameter"].([]any)
				c.Result["chainParameter"] = append(params, map[string]any{"key": "getTransactionFee", "value": 1000})
			}
		}
		calls = append(calls, capture.Calls...)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		for _, c := range calls {
			if c.Path == r.URL.Path && reflect.DeepEqual(c.Params, body) {
				if c.Path == "/wallet/getnowblock" {
					c.Result["block_header"].(map[string]any)["raw_data"].(map[string]any)["timestamp"] = time.Now().UnixMilli()
				}
				if c.Path == "/wallet/getaccountresource" && resources != nil {
					_ = json.NewEncoder(w).Encode(resources)
					return
				}
				_ = json.NewEncoder(w).Encode(c.Result)
				return
			}
		}
		t.Errorf("unexpected Nile request %s %v", r.URL.Path, body)
	}))
	t.Cleanup(server.Close)
	return server.URL
}
