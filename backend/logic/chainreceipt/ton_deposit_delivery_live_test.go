//go:build integration

package chainreceipt

import (
	"context"
	"encoding/json"
	"math/big"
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
			// Reconcile the BOC-based audit to the payer balance change in the
			// separately archived TON Center receipt, including the signed native principal.
			payerRaw := f.Evidence.Parent
			if f.Quote.AssetID == chainassets.TONDepositTestUSDT {
				var trace struct{ Traces []tonCenterTrace }
				if err := json.Unmarshal(f.Evidence.Trace, &trace); err != nil {
					t.Fatal(err)
				}
				payerRaw = nil
				for _, raw := range trace.Traces[0].Transactions {
					var tx tonTransaction
					if err := json.Unmarshal(raw, &tx); err != nil {
						t.Fatal(err)
					}
					h, err := tonHash(tx.Hash)
					if err == nil && h == d.PayerTx {
						payerRaw, err = json.Marshal(map[string][]json.RawMessage{"transactions": {raw}})
						if err != nil {
							t.Fatal(err)
						}
						break
					}
				}
			}
			_, delta, err := tonCostDelta(payerRaw)
			if err != nil {
				t.Fatal(err)
			}
			if f.Quote.AssetID == chainassets.TONTestnetNative {
				principal, ok := new(big.Int).SetString(d.Atoms, 10)
				if !ok {
					t.Fatal(d.Atoms)
				}
				delta.Add(delta, principal)
			}
			funding := a.Matches[0].W5Funding
			if funding == nil || funding.SurplusNano != delta.String() || funding.WalletContributionNano != "0" {
				t.Fatal("W5 funding differs from archived balance change", funding, delta)
			}
			t.Logf("receive=%s mc=%d atoms=%s W5 funding=%+v", d.ReceiveTx, d.MasterSeqno, d.Atoms, *funding)
		})
	}
}
