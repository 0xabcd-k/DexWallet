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
	checkTokenRefundDevnet(t, "usdc", "0.01031", "0.00103", []paymentFixture{
		{"create", "5dc6mE9p4GSsHh4VdocGYWsts9CnuPnC69D8hF8GVo17F1N3SWCoSHH3XfY2KjaW2vf1hy4tUwuZHuoZkjzAPBmF"},
		{"existing", "28jnnub1TMkFt2Zqsdam7Z5bQzqHae8U4YdXmojkciWxrb5BwUtJSzL52LN1kaxXUWiMv147YyJtKPuaT1k4HArS"},
	})
}

func TestMerchantTestUSDTRefundDevnetPreview(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_TEST_USDT_REFUND_PREVIEW") != "1" {
		t.Skip("explicit read-only Devnet RPC required")
	}
	checkTokenRefundDevnet(t, "test-usdt", "0.010205", "0.00102", []paymentFixture{
		{"create", "5ii8epezeh5G3dWUDb5kepUbd6zXDZBvUgoR4zfuEBMke5NKaLopwEDgEZ6mur3opDLdNpC23eE84EEtsiHyFszf"},
		{"existing", "2QUgV9MuxQXcrQyZKBRDCb59ysuEGRPymdfYBqzRGZrWqRrFnc5CopqkejH9G6yGPbZyedVvjJhusX1D55K6fhyt"},
	})
}

type paymentFixture struct{ name, signature string }

func checkTokenRefundDevnet(t *testing.T, token, principal, fee string, tests []paymentFixture) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var original struct {
				Slot, PlatformFundingLamports int64
				Signature                     string
				Quote                         struct{ OrderIdx, QuoteIdx, WalletAddress, Recipient, FeePayer, AmountUSD, USDPerSol, USDPerUSDC, USDPerToken, AssetID, Mint, FeeSol, TotalUSDC, TotalToken, PlatformFundingSol, MessageBase64, MessageSHA256 string }
			}
			raw, err := os.ReadFile("testdata/merchant-" + token + "-" + test.name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(raw, &original); err != nil {
				t.Fatal(err)
			}
			o := original.Quote
			usd := decimal.RequireFromString(o.USDPerSol)
			asset, mint, price, total := SolanaDevnetUSDC, DevnetUSDCMint, o.USDPerUSDC, o.TotalUSDC
			if token == "test-usdt" {
				asset, mint, price, total = o.AssetID, o.Mint, o.USDPerToken, o.TotalToken
				if mint != depositTestUSDTMint || asset != SolanaDevnetTestUSDTPrefix+mint {
					t.Fatal("unexpected test token")
				}
			}
			q := DepositPreview{AssetID: asset, GasAssetID: SolanaDevnetSOL, WalletFeePreview: true, MerchantOrderIdx: o.OrderIdx, QuoteIdx: o.QuoteIdx, SolOrderIdx: o.QuoteIdx,
				WalletAddress: o.WalletAddress, Recipient: o.Recipient, FeePayer: o.FeePayer, SolMessage: o.MessageBase64, MessageSHA256: o.MessageSHA256,
				USDPerCoin: price, GasUSDPerCoin: o.USDPerSol, TargetUSD: o.AmountUSD, EstimatedGas: o.FeeSol, MaxGas: o.FeeSol, GasUSD: decimal.RequireFromString(o.FeeSol).Mul(usd).String(), PayQuantity: total,
				AccountFunding: o.PlatformFundingSol, AccountFundingUSD: decimal.RequireFromString(o.PlatformFundingSol).Mul(usd).String()}
			now := time.Now().Unix()
			book := &DepositQuoteConfig{Version: "token-refund-probe", AsOf: now - 5, ValidUntil: now + 180,

				Assets: []DepositQuoteRate{{AssetID: SolanaDevnetSOL, USDPerCoin: "2000", EstimatedGas: "0"}, {AssetID: q.AssetID, USDPerCoin: "1.01", EstimatedGas: "0"}}}
			node := Endpoint{Network: SolanaDevnet, URL: "https://api.devnet.solana.com"}
			route := &SolanaDepositFeeConfig{FeePayer: q.FeePayer, Recipient: q.Recipient}
			quote := (*Service).QuoteMerchantUSDCRefund
			if token == "test-usdt" {
				node.TestUSDTContract = mint
				book.SolanaTestUSDT, book.SolanaTestUSDTReviewAfter = route, time.Minute
				quote = (*Service).QuoteMerchantTestUSDTRefund
			} else {
				book.SolanaUSDC, book.SolanaUSDCReviewAfter = route, time.Minute
			}
			s, err := New(Config{Timeout: 18 * time.Second, Networks: []Endpoint{node}, DepositQuotes: book}, limitFunc(func(context.Context, int64) error { return nil }))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			p, v, err := quote(s, ctx, 1, q, test.signature, original.Signature, original.Slot, original.PlatformFundingLamports)
			if err != nil {
				t.Fatal(err)
			}
			if p.Principal.String() != principal || p.FeeQuantity.String() != fee || v.AssetRate.String() != "1.01" || v.Rate.String() != "2000" || v.Funding != 0 {
				t.Fatal("unexpected refund amounts", p, v)
			}
			t.Logf("original_slot=%d payment_funding=%d principal=%s original_fee=%s asset=%s", original.Slot, original.PlatformFundingLamports, p.Principal, p.FeeQuantity, asset)
			for _, recipient := range []string{q.WalletAddress, "ChgLxYVNZWx1PJMxwT7WLaGtFhme7jgM4bo6uGwieinR"} {
				atoms := p.Principal.Shift(solanaspl.Decimals).String()
				plan, err := s.SolReturnTransfer(ctx, q.AssetID, q.FeePayer, recipient, atoms)
				if err != nil {
					t.Fatal(err)
				}
				if plan.CreateATA != (recipient != q.WalletAddress) || plan.Fee != v.Fee || (plan.Funding > 0) != plan.CreateATA {
					t.Fatal("fee or ATA changed", plan.Fee, plan.Funding)
				}
				tr, err := solanaspl.New(q.FeePayer, recipient, mint, atoms, plan.CreateATA)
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
