package chainassets

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func originalMerchantTON(t *testing.T) DepositPreview {
	t.Helper()
	b, err := os.ReadFile("../chainreceipt/testdata/ton-merchant-payment.json")
	if err != nil {
		t.Fatal(err)
	}
	var payment struct{ Original DepositPreview }
	if err = json.Unmarshal(b, &payment); err != nil {
		t.Fatal(err)
	}
	return payment.Original
}

func TestMerchantTONRefundPreview(t *testing.T) {
	raw, err := os.ReadFile("testdata/ton-merchant-refund.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*tonCapture, *DepositPreview)
	}{
		{"full net principal", nil},
		{"stale trace for smaller transfer", func(f *tonCapture, _ *DepositPreview) { f.Attempts[1].Trace = f.Attempts[0].Trace }},
		{"platform cannot pay", func(f *tonCapture, _ *DepositPreview) { f.Accounts[tonDepositPlatform]["balance"] = 10000000 }},
		{"wrong wallet", func(_ *tonCapture, q *DepositPreview) { q.WalletAddress = tonDepositPlatform }},
		{"wrong sender", func(_ *tonCapture, q *DepositPreview) { q.FeePayer = tonDepositUser }},
		{"combination payment", func(_ *tonCapture, q *DepositPreview) { q.CombinedBalanceUSD = "0.01" }},
		{"Jetton payment", func(_ *tonCapture, q *DepositPreview) { q.AssetID = TONDepositTestUSDT }},
		{"changed original rate", func(_ *tonCapture, q *DepositPreview) { q.GasUSDPerCoin = "1200"; q.USDPerCoin = "1200" }},
		{"budget underreported", func(_ *tonCapture, q *DepositPreview) { q.EstimatedGas = "0.001"; q.MaxGas = q.EstimatedGas }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f tonCapture
			if err := json.Unmarshal(raw, &f); err != nil {
				t.Fatal(err)
			}
			q := originalMerchantTON(t)
			if tc.change != nil {
				tc.change(&f, &q)
			}
			now := time.Unix(int64(f.Head["gen_utime"].(float64)), 0)
			s := service(t, TONTestnet, f.replay(t), func(c *Config) {
				c.DepositQuotes = &DepositQuoteConfig{Version: "test-refund", AsOf: now.Unix() - 10, ValidUntil: now.Unix() + 20,
					Assets: []DepositQuoteRate{{TONTestnetNative, "2", "0.001"}}, TONNative: &TONDepositFeeConfig{tonDepositPlatform, c.Networks[0].URL}}
			})
			v, err := s.estimateMerchantTONRefund(context.Background(), 1, q, func() time.Time { return now })
			if tc.change != nil {
				if err == nil {
					t.Fatal("unsafe refund", v)
				}
				return
			}
			if err != nil || v.Rate.String() != "2" || v.Sent.String() != "0.010044242" || v.Gain.String() != "0.010000014" || v.RecipientFee.String() != "0.000044228" ||
				v.NetworkFee.String() != "0.000556697" || v.Cap.String() != "0.000556713" || v.ExpiresAt != now.Add(20*time.Second).UnixMilli() {
				t.Fatalf("original principal or current refund costs differ: %+v %v", v, err)
			}
		})
	}
}
