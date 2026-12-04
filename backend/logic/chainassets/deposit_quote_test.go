package chainassets

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestDepositPreview(t *testing.T) {
	cfg := DepositQuoteConfig{Version: "fixture-1", AsOf: 100, ValidUntil: 200, Assets: []DepositQuoteRate{
		{BaseSepoliaETH, "2000", "0.00001"}, {BaseSepolia + ":usdc", "0.98", "0.0001"},
		{SolanaDevnet + ":sol", "3", "0"},
	}}
	service, err := New(Config{DepositQuotes: &cfg}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	q, err := service.PreviewDeposit(BaseSepolia+":usdc", "10", time.Unix(120, 0))
	if err != nil || q.PayQuantity != "10.408164" || q.GasUSD != "0.2" || q.NetUSD != "10.00" || q.TargetUSD != "10.00" || q.GasAssetID != BaseSepoliaETH || q.ExpiresAt != 150000 || q.Version != cfg.Version {
		t.Fatal(q, err)
	}
	for _, tc := range []struct{ asset, target, want string }{
		{BaseSepoliaETH, "0.01", "0.000015"}, {SolanaDevnet + ":sol", "0.01", "0.003333334"},
	} {
		q, err := service.PreviewDeposit(tc.asset, tc.target, time.Unix(199, 0))
		if err != nil || q.PayQuantity != tc.want || q.NetUSD != tc.target || q.ExpiresAt != 200000 {
			t.Fatal(q, err)
		}
	}
	for _, at := range []int64{99, 200, 201} {
		if _, err := service.PreviewDeposit(BaseSepoliaETH, "1", time.Unix(at, 0)); err == nil {
			t.Fatal(at)
		}
	}
	for _, input := range []string{"0", "1e2", "1.001", "0.010", "01", "-1", "1000000000000000000"} {
		if _, err := service.PreviewDeposit(BaseSepoliaETH, input, time.Unix(101, 0)); err == nil {
			t.Fatal(input)
		}
	}
	if _, err := service.PreviewDeposit(SolanaDevnet+":sol", "999999999999999999.99", time.Unix(110, 0)); err == nil {
		t.Fatal("accepted quantity outside u64")
	}
	if service.HasDepositPreview(BaseMainnet+":eth", time.Unix(110, 0)) || service.HasDepositPreview(TRONNile+":trx", time.Unix(110, 0)) {
		t.Fatal("unconfigured preview")
	}
}

func TestDepositSheetValidation(t *testing.T) {
	valid := DepositQuoteRate{BaseSepoliaETH, "2000", "0.000003"}
	for _, rows := range [][]DepositQuoteRate{nil, {valid, valid}, {{BaseMainnet + ":eth", "1", "0"}}, {{TONTestnet + ":usdt:other", "1", "0"}}, {{BaseSepolia + ":usdc", "1", "0"}},
		{{BaseSepoliaETH, "0", "0"}}, {{BaseSepoliaETH, "1e4", "0"}}, {{BaseSepoliaETH, "2000", ""}}, {{BaseSepoliaETH, "2000", "0.0000000000000000001"}}} {
		if s, err := New(Config{DepositQuotes: &DepositQuoteConfig{Version: "fixture", AsOf: 1, ValidUntil: 20, Assets: rows}}, nil); err == nil {
			s.Close()
			t.Fatal(rows)
		}
	}
}

func TestDepositQuotesUseExactTestAssetIDs(t *testing.T) {
	const node = "http://127.0.0.1:1"
	endpoints := []Endpoint{{Network: TONTestnet, URL: node, TestUSDTContract: tonOwner}, {Network: SolanaDevnet, URL: node, TestUSDTContract: solOwner}, {Network: TRONNile, URL: node, TestUSDTContract: tronOwner}}
	assets := []string{TONTestnet + ":ton", TONTestnet + ":usdt:" + tonOwner, BaseSepoliaETH, BaseSepolia + ":usdc", SolanaDevnet + ":sol", SolanaDevnet + ":usdc", SolanaDevnet + ":usdt:" + solOwner, TRONNile + ":trx", TRONNile + ":usdt:" + tronOwner}
	cfg := &DepositQuoteConfig{Version: "four-networks", AsOf: 100, ValidUntil: 200}
	for _, id := range assets {
		cfg.Assets = append(cfg.Assets, DepositQuoteRate{id, "2", "0.000001"})
	}
	s, err := New(Config{Networks: endpoints, DepositQuotes: cfg}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range assets {
		q, err := s.PreviewDeposit(id, "1", time.Unix(110, 0))
		if err != nil || q.AssetID != id || q.NetUSD != "1.00" || q.PayQuantity != "0.500001" {
			t.Fatal(id, q, err)
		}
	}
	if _, err := s.PreviewDeposit(TRONNile+":usdt", "1", time.Unix(110, 0)); err == nil {
		t.Fatal("accepted unspecified test token")
	}
}

func TestBeneficiaryGrossDeposit(t *testing.T) {
	const asset = BaseSepolia + ":usdc"
	cfg := DepositQuoteConfig{Version: "gross", AsOf: 100, ValidUntil: 200, Assets: []DepositQuoteRate{
		{BaseSepoliaETH, "1", "0"}, {asset, "1", "0"},
	}}
	service, err := New(Config{DepositQuotes: &cfg}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	now := time.Unix(120, 0)
	prices := depositPrices{pay: decimal.NewFromInt(1), native: decimal.NewFromInt(2), until: now.Add(time.Minute)}
	amount := depositAmount{usd: "10", beneficiary: &DepositBeneficiary{UserID: 2, Idx: "recipient"}}
	for _, tc := range []struct{ gas, alreadyPaid, pay, net string }{
		{"0", "0", "10", "10.00"}, {"0.5", "0", "10", "9.00"},
		{"0.5", "0.2", "9.6", "9.00"}, {"0.5", "0.5", "9", "9.00"},
	} {
		q, err := service.depositQuote(asset, amount, decimal.RequireFromString(tc.gas), decimal.RequireFromString(tc.alreadyPaid), now, prices)
		if err != nil || q.GrossUSD != "10.00" || q.PayQuantity != tc.pay || q.NetUSD != tc.net || q.Beneficiary != amount.beneficiary {
			t.Fatal(tc, q, err)
		}
	}
	if _, err := service.depositQuote(asset, amount, decimal.NewFromInt(5), decimal.Zero, now, prices); err == nil {
		t.Fatal("accepted a deposit with no proceeds")
	}
	prices.pay = decimal.RequireFromString("0.98")
	q, err := service.depositQuote(asset, amount, decimal.Zero, decimal.Zero, now, prices)
	if err != nil || q.PayQuantity != "10.204081" || q.NetUSD != "10.00" {
		t.Fatal(q, err)
	}
	principal, err := q.ReceivedDepositUSD(decimal.RequireFromString(q.PayQuantity), prices.pay)
	if err != nil || principal.String() != "10" {
		t.Fatal(principal, err)
	}
	if _, err = q.ReceivedDepositUSD(decimal.RequireFromString("10.204080"), prices.pay); err == nil {
		t.Fatal("credited a short payment")
	}
}

func TestSelfDepositWalletPaidGas(t *testing.T) {
	cfg := DepositQuoteConfig{Version: "fee-split", AsOf: 100, ValidUntil: 200, Assets: []DepositQuoteRate{
		{TONTestnetNative, "2", "0"}, {TONDepositTestUSDT, "0.98", "0"},
	}}
	s, err := New(Config{Networks: []Endpoint{{Network: TONTestnet, URL: "http://127.0.0.1:1", TestUSDTContract: TONDepositTestMaster}}, DepositQuotes: &cfg}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Unix(120, 0)
	prices := depositPrices{pay: decimal.RequireFromString("0.98"), native: decimal.NewFromInt(2), until: now.Add(time.Minute)}
	quote := func(senderPaid string) (DepositPreview, error) {
		return s.depositQuote(TONDepositTestUSDT, depositAmount{usd: "10"}, decimal.RequireFromString("0.5"), decimal.RequireFromString(senderPaid), now, prices)
	}
	for _, tc := range []struct{ paid, quantity string }{
		{"0", "11.22449"}, {"0.2", "10.816327"}, {"0.5", "10.204082"},
	} {
		q, err := quote(tc.paid)
		if err != nil || q.GasUSD != "1" || q.EstimatedGas != "0.5" || q.NetUSD != "10.00" || q.PayQuantity != tc.quantity {
			t.Fatal(tc, q, err)
		}
	}
	for _, paid := range []string{"-0.01", "0.500000001"} {
		if _, err := quote(paid); err == nil {
			t.Fatal("accepted invalid wallet fee", paid)
		}
	}
}
