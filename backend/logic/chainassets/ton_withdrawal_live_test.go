//go:build integration

package chainassets

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"golang.org/x/time/rate"
)

func TestLiveTONWithdrawalPreview(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_TON_WITHDRAWAL_PREVIEW") != "1" {
		t.Skip("explicit read-only TON Testnet validation")
	}
	const api = "https://testnet.tonapi.io"
	now := time.Now().Unix()
	c := Config{Timeout: 25 * time.Second, Networks: []Endpoint{{Network: TONTestnet, URL: api}}, DepositQuotes: &DepositQuoteConfig{Version: "ton-withdrawal-readonly", AsOf: now - 1, ValidUntil: now + 300, Assets: []DepositQuoteRate{{AssetID: tonDepositAsset, USDPerCoin: "10", EstimatedGas: "0"}}}}
	s, err := New(c, allow)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Three back-to-back scenarios share the public emulator quota.
	s.publicTonAPI.SetLimit(rate.Every(2 * time.Second))
	cfg := TONWithdrawalConfig{Treasury: "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212", TonAPIURL: api, FeeBudgetNano: 1000000}
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := wallet.AddressFromPubKey(pub, wallet.ConfigV5R1Final{NetworkGlobalID: tonTestnetGlobalID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct{ state, address, key string }{
		{"active", "0:100769e6dae579cfbc5ca1637c88d6c83a6c2195b3e571f1e35f20b45b2fa4d0", ""},
		{"uninit", "0:0a8aa130219132959f7fe5096918597273462b12d12a2c51175844263b285e53", "ad717fcbf82906341200620945abcec7bfb2bb60a3b3da5f2990b5344a680fbe"},
		{"nonexist", fresh.StringRaw(), hex.EncodeToString(pub)},
	} {
		t.Run(v.state, func(t *testing.T) {
			q, err := s.PreviewTONWithdrawal(context.Background(), 1, cfg, v.address, v.key, decimal.New(11, -2))
			if err != nil {
				t.Fatal(err)
			}
			if q.RecipientState != v.state || !q.Sent.Equal(decimal.New(1, -2)) || !q.EstimatedGain.Add(q.RecipientFee).Equal(q.Sent) ||
				!q.Sent.Add(q.PlatformFee).Mul(q.USDPerTON).Truncate(2).Equal(q.EstimatedDebitUSD) || !q.PlatformFee.IsPositive() || q.PlatformFee.GreaterThan(q.FeeBudget) || !q.ExpiresAt.After(time.Now()) {
				t.Fatalf("inconsistent preview %+v", q)
			}
			t.Logf("state=%s sent=%s gain=%s recipientFee=%s platformFee=%s feeCap=%s estimatedDebitUSD=%s", q.RecipientState, q.Sent, q.EstimatedGain, q.RecipientFee, q.PlatformFee, q.FeeBudget, q.EstimatedDebitUSD)
		})
	}
}
