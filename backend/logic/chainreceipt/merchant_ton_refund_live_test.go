//go:build integration

package chainreceipt

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// Read the signed A07 payment and the separate change transfer from Testnet.
// Neither transaction is submitted again.
func TestLiveMerchantTONRefundHistory(t *testing.T) {
	url := os.Getenv("DEXWALLET_TEST_TON_REFUND_RPC")
	if url == "" {
		t.Skip("explicit read-only TON Testnet archive required")
	}
	node, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: url}}, Timeout: 30 * time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	var payment struct {
		Original                                                    chainassets.DepositPreview
		UserSignature, PlatformSignature, DispatchHash, ReceiveHash string
	}
	data, err := os.ReadFile("testdata/ton-merchant-payment.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &payment); err != nil {
		t.Fatal(err)
	}
	user, _ := hex.DecodeString(payment.UserSignature)
	platform, _ := hex.DecodeString(payment.PlatformSignature)
	r, err := payment.Original.TONRelay(user, platform)
	if err != nil || r.DispatchHash != payment.DispatchHash {
		t.Fatal("original W5 dispatch", err)
	}
	ctx := context.Background()
	proof, err := node.ReadTONDepositEvidence(ctx, r.DispatchHash)
	if err != nil {
		t.Fatal(err)
	}
	receipt, fees, err := VerifyTONDeposit(proof, r)
	if err != nil || receipt.Transaction.Signature != payment.ReceiveHash || receipt.Event.Atoms != "11221427" || fees.String() != "1221423" || receipt.PlatformStorageNano != 9 {
		t.Fatal("original merchant TON payment", receipt.Transaction.Signature, fees, err)
	}
	var change tonWithdrawalSample
	data, err = os.ReadFile("testdata/ton-merchant-return.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &change); err != nil {
		t.Fatal(err)
	}
	if change.Request.Sender != r.Recipient || change.Request.Recipient != r.Sender {
		t.Fatal("unrelated change")
	}
	evidence, err := node.ReadTONSendEvidence(ctx, chainassets.TONTestnet, change.Request.BodyHash)
	if err != nil {
		t.Fatal(err)
	}
	costs, err := VerifyTONMerchantReturn(change.Request, evidence)
	if err != nil || costs.RecipientGainNano != "27" || costs.SentNano != "37" {
		t.Fatal(costs, err)
	}
	t.Logf("payment %s, change %s", receipt.Transaction.Signature, costs.RecipientTx)
}
