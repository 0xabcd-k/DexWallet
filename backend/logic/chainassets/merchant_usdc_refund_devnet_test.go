//go:build integration

package chainassets

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/shopspring/decimal"
)

// The public user signatures supplement the two archived 6.5 checkout messages.
// No signer or broadcast is involved. The second destination is only a control
// for simulating a closed ATA, never an alternative recipient for the order.
func TestMerchantUSDCRefundDevnetPreview(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_USDC_REFUND_PREVIEW") != "1" {
		t.Skip("explicit read-only Devnet RPC required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	for _, test := range []struct{ name, signature string }{
		{"create", "5dc6mE9p4GSsHh4VdocGYWsts9CnuPnC69D8hF8GVo17F1N3SWCoSHH3XfY2KjaW2vf1hy4tUwuZHuoZkjzAPBmF"},
		{"existing", "28jnnub1TMkFt2Zqsdam7Z5bQzqHae8U4YdXmojkciWxrb5BwUtJSzL52LN1kaxXUWiMv147YyJtKPuaT1k4HArS"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var original struct {
				Slot, PlatformFundingLamports int64
				Signature                     string
				Quote                         struct{ OrderIdx, QuoteIdx, WalletAddress, Recipient, FeePayer, AmountUSD, USDPerSol, USDPerUSDC, FeeSol, TotalUSDC, PlatformFundingSol, MessageBase64, MessageSHA256 string }
			}
			raw, err := os.ReadFile("testdata/merchant-usdc-" + test.name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(raw, &original); err != nil {
				t.Fatal(err)
			}
			o := original.Quote
			usd := decimal.RequireFromString(o.USDPerSol)
			q := DepositPreview{AssetID: SolanaDevnetUSDC, GasAssetID: SolanaDevnetSOL, WalletFeePreview: true, MerchantOrderIdx: o.OrderIdx, QuoteIdx: o.QuoteIdx, SolOrderIdx: o.QuoteIdx,
				WalletAddress: o.WalletAddress, Recipient: o.Recipient, FeePayer: o.FeePayer, SolMessage: o.MessageBase64, MessageSHA256: o.MessageSHA256,
				USDPerCoin: o.USDPerUSDC, GasUSDPerCoin: o.USDPerSol, TargetUSD: o.AmountUSD, EstimatedGas: o.FeeSol, MaxGas: o.FeeSol, GasUSD: decimal.RequireFromString(o.FeeSol).Mul(usd).String(), PayQuantity: o.TotalUSDC,
				AccountFunding: o.PlatformFundingSol, AccountFundingUSD: decimal.RequireFromString(o.PlatformFundingSol).Mul(usd).String()}
			now := time.Now().Unix()
			book := &DepositQuoteConfig{Version: "usdc-refund-probe", AsOf: now - 5, ValidUntil: now + 180,
				SolanaUSDC: &SolanaDepositFeeConfig{FeePayer: q.FeePayer, Recipient: q.Recipient}, SolanaUSDCReviewAfter: time.Minute,
				Assets: []DepositQuoteRate{{AssetID: SolanaDevnetSOL, USDPerCoin: "2000", EstimatedGas: "0"}, {AssetID: q.AssetID, USDPerCoin: "1.01", EstimatedGas: "0"}}}
			s, err := New(Config{Timeout: 18 * time.Second, Networks: []Endpoint{{Network: SolanaDevnet, URL: "https://api.devnet.solana.com"}}, DepositQuotes: book}, limitFunc(func(context.Context, int64) error { return nil }))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			p, v, err := s.QuoteMerchantUSDCRefund(ctx, 1, q, test.signature, original.Signature, original.Slot, original.PlatformFundingLamports)
			if err != nil {
				t.Fatal(err)
			}
			if p.Principal.String() != "0.01031" || p.FeeQuantity.String() != "0.00103" || v.AssetRate.String() != "1.01" || v.Rate.String() != "2000" || v.Funding != 0 {
				t.Fatal("unexpected refund amounts", p, v)
			}
			t.Logf("original_slot=%d payment_funding=%d principal=%s USDC original_fee=%s USDC", original.Slot, original.PlatformFundingLamports, p.Principal, p.FeeQuantity)
			for _, recipient := range []string{q.WalletAddress, "ChgLxYVNZWx1PJMxwT7WLaGtFhme7jgM4bo6uGwieinR"} {
				atoms := p.Principal.Shift(solanaspl.Decimals).String()
				plan, err := s.SolReturnTransfer(ctx, q.AssetID, q.FeePayer, recipient, atoms)
				if err != nil {
					t.Fatal(err)
				}
				if plan.CreateATA != (recipient != q.WalletAddress) || plan.Fee != v.Fee || (plan.Funding > 0) != plan.CreateATA {
					t.Fatal("fee or ATA changed", plan.Fee, plan.Funding)
				}
				tr, err := solanaspl.New(q.FeePayer, recipient, DevnetUSDCMint, atoms, plan.CreateATA)
				if err != nil {
					t.Fatal(err)
				}
				if got := checkSimulatedToken(t, ctx, s, plan.Message, tr, q.FeePayer, uint64(plan.Funding)); got != uint64(plan.Fee) {
					t.Fatal("fee changed", got)
				}
			}
		})
	}
}
