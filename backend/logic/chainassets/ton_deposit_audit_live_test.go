//go:build integration

package chainassets

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"os"
	"testing"
	"time"
)

// Read only. Each archived recharge was forwarded by the platform W5; match
// its payer transaction independently of the dispatch lookup and receiver.
func TestLiveTONDepositAuthorizationAudit(t *testing.T) {
	endpoint := os.Getenv("DEXWALLET_TEST_TON_AUTHORIZATION_RPC")
	if endpoint == "" {
		t.Skip("explicit read-only TON testnet archive required")
	}
	s, err := New(Config{Networks: []Endpoint{{Network: TONTestnet, URL: endpoint, TestUSDTContract: TONDepositTestMaster}}, Timeout: 30 * time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, name := range []string{"ton-self-deposit-credit", "ton-beneficiary-deposit", "ton-self-deposit-jetton-repeat", "ton-jetton-beneficiary-deposit"} {
		t.Run(name, func(t *testing.T) {
			f := loadTONAuditSample(t, name)
			var expected string
			for _, tx := range f.Evidence.Parent.Transactions {
				expected = tx.Hash
			}
			for _, trace := range f.Evidence.Trace.Traces {
				for _, tx := range trace.Transactions {
					addr, err := normalizeAddress(Network{ID: TONTestnet, Testnet: true, Family: TON}, tx.Account)
					if err == nil && addr == f.Quote.WalletAddress {
						expected = tx.Hash
					}
				}
			}
			want, err := base64.StdEncoding.DecodeString(expected)
			if err != nil || len(want) != 32 {
				t.Fatal("missing archived payer transaction")
			}
			a, err := s.AuditTONDepositAuthorization(context.Background(), f.Quote, f.UserSignature, f.OrderSignature)
			if err != nil || a.Status != TONAuthorizationSeen || len(a.Matches) != 1 || a.Matches[0].PayerTx != hex.EncodeToString(want) || a.Matches[0].RelayAddress != f.Quote.FeePayer || !a.Matches[0].PaymentForwarded {
				t.Fatalf("archive audit %+v: %v", a, err)
			}
			t.Logf("mc=%d shard_time=%d transactions=%d payer_tx=%s", a.MasterSeqno, a.ShardTime, a.Checked, a.Matches[0].PayerTx)
		})
	}
}
