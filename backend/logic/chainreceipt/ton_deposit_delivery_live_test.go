//go:build integration

package chainreceipt

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func TestLiveTONDepositDeliveryAudit(t *testing.T) {
	endpoint := os.Getenv("DEXWALLET_TEST_TON_AUTHORIZATION_RPC")
	if endpoint == "" {
		t.Skip("explicit read-only TON testnet archive required")
	}
	node, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: endpoint, TestUSDTContract: chainassets.TONDepositTestMaster}}, Timeout: 30 * time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	for _, c := range tonDeliverySamples {
		t.Run(c.name, func(t *testing.T) {
			f := loadTONDelivery(t, c.name)
			ctx, stop := context.WithTimeout(context.Background(), time.Minute)
			defer stop()
			a, err := AuditTONDeposit(ctx, node, f.Quote, f.UserSignature, f.OrderSignature)
			if err != nil || len(a.Matches) != 1 || len(a.Deliveries) != 1 {
				t.Fatal(a, err)
			}
			d := a.Deliveries[0]
			if d.Status != TONDeliveryReceived || d.ReceiveTx != c.receive || d.PayerTx != a.Matches[0].PayerTx || d.Atoms != c.atoms || d.AssetID != f.Quote.AssetID {
				t.Fatal(d)
			}
			t.Logf("receive=%s mc=%d atoms=%s", d.ReceiveTx, d.MasterSeqno, d.Atoms)
		})
	}
}
