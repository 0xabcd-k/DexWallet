//go:build integration

package chainreceipt

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// Read the signed A07 payment and separate change and refund transfers from Testnet.
// No transaction is submitted.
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
	var archive struct {
		Attempt struct {
			Seqno, ValidUntil           uint32
			SentNano                    int64
			PlatformSignature, BodyHash string
		}
	}
	data, err = os.ReadFile("testdata/ton-merchant-refund.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &archive); err != nil {
		t.Fatal(err)
	}
	a := archive.Attempt
	plan := chainassets.TONMerchantReturn{Seqno: a.Seqno, ValidUntil: a.ValidUntil, SentNano: a.SentNano}
	_, hash, _, err := plan.Signed(payment.Original, nil, a.PlatformSignature)
	if err != nil || hash != a.BodyHash {
		t.Fatal("original refund signature", err)
	}
	evidence, err = node.ReadTONSendEvidence(ctx, chainassets.TONTestnet, hash)
	if err != nil {
		t.Fatal(err)
	}
	req := TONSentRequest{Sender: r.Recipient, Recipient: r.Sender, Atoms: strconv.FormatInt(a.SentNano, 10), BodyHash: hash}
	refund, err := VerifyTONMerchantReturnAttempt(req, evidence, payment.Original, plan)
	if err != nil || refund.RecipientTx != "c7679e3c0c14c84ec8d400f42610d5d1d5e753d67dbe52d051713a613bfcb3ef" || refund.RecipientGainNano != "10000014" || refund.ChargeableNano != "512469" || refund.RecipientFeeNano != "44388" {
		t.Fatal(refund, err)
	}
	t.Logf("payment %s, change %s, refund %s", receipt.Transaction.Signature, costs.RecipientTx, refund.RecipientTx)
}
