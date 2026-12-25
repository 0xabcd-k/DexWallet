package chainassets

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestTONShortfallKeepsOriginalAtoms(t *testing.T) {
	start := time.Unix(1800000000, 0)
	prices := depositPrices{pay: decimal.RequireFromString("1.013"), native: decimal.RequireFromString("3.77"), until: start.Add(20 * time.Second)}
	gap := tonGap{atoms: "12345", expires: start.Unix() + 180}
	for _, gas := range []decimal.Decimal{decimal.Zero, decimal.RequireFromString("0.0027182")} {
		quote, err := gap.preview(TONDepositTestUSDT, tonJettonDecimals, gas, decimal.Zero, start, prices)
		if err != nil || quote.PayQuantity != "0.012345" || quote.USDPerCoin != "1.013" || quote.GasUSDPerCoin != "3.77" || quote.MaxGas != gas.String() || quote.ExpiresAt != prices.until.UnixMilli() {
			t.Fatal("test USDT principal changed or stale rates permitted", quote, err)
		}
	}
	gap.atoms = "9007199254740993"
	gap.expires = start.Unix() + 10
	prices.pay = prices.native
	quote, err := gap.preview(TONTestnetNative, 9, decimal.RequireFromString("0.001"), decimal.Zero, start, prices)
	if err != nil || quote.PayQuantity != "9007199.254740993" || quote.ExpiresAt >= gap.expires*1000 {
		t.Fatal("rounded TON principal or expired request", quote, err)
	}
	if _, err = gap.preview(TONTestnetNative, 9, decimal.Zero, decimal.Zero, time.Unix(gap.expires, 0), prices); err == nil {
		t.Fatal("quoted after collection deadline")
	}
}
