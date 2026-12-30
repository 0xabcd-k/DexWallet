package chainassets

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/marketdata"
	"github.com/shopspring/decimal"
)

func TestHoldingReferenceValues(t *testing.T) {
	node := func(chainID string) *httptest.Server {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			method, _ := rpcInput(t, r)
			switch method {
			case "eth_chainId":
				rpcResult(w, chainID)
			case "eth_getBalance":
				rpcResult(w, "0x1")
			case "eth_call":
				rpcResult(w, fmt.Sprintf("0x%064x", 9007199254740993))
			default:
				t.Error(method)
			}
		}))
		t.Cleanup(server.Close)
		return server
	}
	now := time.Now()
	c := Config{Networks: []Endpoint{
		{Network: BaseMainnet, URL: node("0x2105").URL},
		{Network: BaseSepolia, URL: node("0x14a34").URL},
	}, DepositQuotes: &DepositQuoteConfig{Version: "sheet", AsOf: now.Add(-time.Minute).Unix(), ValidUntil: now.Add(time.Minute).Unix(),
		Assets: []DepositQuoteRate{{BaseSepoliaETH, "2000", "0"}}}}
	sheet, err := New(c, allow)
	if err != nil {
		t.Fatal(err)
	}
	defer sheet.Close()
	if r := query(t, sheet, BaseSepolia, evmOwner); r.Items[0].ReferenceUSD != "0.000000000000002" || r.Items[1].ReferenceUSD != "" {
		t.Fatal(r)
	}
	if r := query(t, sheet, BaseMainnet, evmOwner); r.Items[0].ReferenceUSD != "" || r.Items[0].Quantity != "0.000000000000000001" {
		t.Fatal(r)
	}

	table := marketdata.Table{
		"ETH":  {Symbol: "ETH", USDPerCoin: decimal.NewFromInt(2000), ObservedMicros: now.Add(-2 * time.Minute).UnixMicro()},
		"USDC": {Symbol: "USDC", USDPerCoin: decimal.New(98, -2), ObservedMicros: now.UnixMicro()},
	}
	c.DepositQuotes = &DepositQuoteConfig{Version: "fees", Market: &DepositMarketConfig{marketdata.Kraken, time.Minute},
		Assets: []DepositQuoteRate{{BaseSepoliaETH, "", "0"}}}
	var readErr error
	s, err := NewWithMarketRates(c, allow, readRates(func(context.Context) (marketdata.Table, error) { return table, readErr }))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if r := query(t, s, BaseMainnet, evmOwner); r.Items[0].ReferenceUSD != "" || r.Items[1].ReferenceUSD != "8827055269.64617314" {
		t.Fatal(r)
	}
	if r := query(t, s, BaseSepolia, evmOwner); r.Items[1].ReferenceUSD != "" {
		t.Fatal("unconfigured test asset valued", r)
	}
	readErr = errors.New("no market data")
	if r := query(t, s, BaseMainnet, evmOwner); r.Items[1].ReferenceUSD != "" || r.Items[1].Quantity != "9007199254.740993" || r.Items[1].Status != StatusOK {
		t.Fatal(r)
	}
}
