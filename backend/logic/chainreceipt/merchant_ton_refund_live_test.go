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

// Re-read the three finalized Jetton traces by the stored W5 signatures, without
// signing or broadcasting. The change transfer is independent of the principal.
func TestLiveMerchantTONUSDTRefundHistory(t *testing.T) {
	testLiveMerchantTONUSDTRefundHistory(t, false)
}

func TestLiveMerchantCombinedTONUSDTRefundHistory(t *testing.T) {
	testLiveMerchantTONUSDTRefundHistory(t, true)
}

func testLiveMerchantTONUSDTRefundHistory(t *testing.T, combined bool) {
	t.Helper()
	prefix := "ton-merchant-usdt"
	receive, paid, paymentFee, changeAmount := "092f40e6877fae382d82edbf3494a1ad8ae3caa7e75d0164cad4ae145aa5213b", "2709990", "4.4374125", "0.000004"
	returned, funding := "5f6d7c51e7e0988352022006a55cda0e10ed9916615dfc4ac5826eddf50053b8", "105340"
	if combined {
		prefix = "ton-combined-usdt"
		receive, paid, paymentFee, changeAmount = "0669e6dcb063694c99c801726cef30ade9f7dc7722f6c063236f656b0794fab8", "370944", "2.21838125", "0.000003"
		returned, funding = "df4c3b5c399cf88de27890a16236c0de0ac2765d6a642f3f1e8560ac99e4735a", "23254"
	}
	url := os.Getenv("DEXWALLET_TEST_TON_REFUND_RPC")
	if url == "" {
		t.Skip("explicit read-only TON Testnet archive required")
	}
	node, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: url, TestUSDTContract: chainassets.TONDepositTestMaster}}, Timeout: 30 * time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	var change struct {
		Original            chainassets.DepositPreview
		Plan                chainassets.TONMerchantReturn
		Signature, BodyHash string
	}
	var payment struct {
		Original                                                   chainassets.DepositPreview
		QuoteIdx, UserSignature, OrderSignature, PlatformSignature string
	}
	for file, v := range map[string]any{prefix + "-return": &change, prefix + "-dispatch": &payment} {
		data, e := os.ReadFile("testdata/" + file + ".json")
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(data, v); e != nil {
			t.Fatal(e)
		}
	}
	q := change.Original
	if combined {
		q = payment.Original
		if q.CombinedBalanceUSD != "3.00" || q.TargetUSD != "0.10" {
			t.Fatal("wrong original USD split")
		}
	}
	user, _ := hex.DecodeString(payment.UserSignature)
	platform, _ := hex.DecodeString(payment.PlatformSignature)
	relay, err := q.TONRelay(user, platform)
	if err != nil || payment.QuoteIdx != q.QuoteIdx || relay.Jetton == nil {
		t.Fatal("original USDT payment", err)
	}
	bound, err := q.BindTONDeposit(payment.UserSignature, payment.OrderSignature)
	if err != nil || bound.AuthHash != relay.AuthHash {
		t.Fatal("order signature", err)
	}
	ctx := context.Background()
	proof, err := node.ReadTONJettonDepositEvidence(ctx, relay)
	if err != nil {
		t.Fatal(err)
	}
	receipt, fees, costs, err := VerifyTONJettonDeposit(proof, relay)
	if err != nil || receipt.Transaction.Signature != receive || receipt.Event.Atoms != paid || !fees.IsInt64() {
		t.Fatal("original Jetton receipt", receipt.Transaction.Signature, err)
	}
	charged, due, err := q.MerchantJettonSettlement(receipt.Event.Atoms, fees.Int64(), receipt.PlatformStorageNano, costs.SenderPaid)
	if err != nil || charged.String() != paymentFee || due.String() != changeAmount || due.Shift(6).IntPart() != change.Plan.JettonAtoms {
		t.Fatal(charged, due, err)
	}
	t.Logf("payment=%s total=%s storage=%d sender=%d excess=%d reserve=%d surplus=%d credited=%s feeUSD=%s due=%s", receipt.Transaction.Signature, fees, receipt.PlatformStorageNano, costs.SenderPaid, costs.Excess, costs.Reserve, costs.Surplus, receipt.Event.Atoms, charged, due)
	_, hash, _, err := change.Plan.Signed(q, nil, change.Signature)
	if err != nil || hash != change.BodyHash {
		t.Fatal("change signature", err)
	}
	proof, err = node.ReadTONJettonWithdrawalEvidence(ctx, hash, relay.Sender)
	if err != nil {
		t.Fatal(err)
	}
	cost, err := VerifyTONMerchantJettonReturn(ctx, node, q, change.Plan, hash, &proof)
	if err != nil || cost.RecipientTx != returned || cost.Atoms != due.Shift(6).String() || cost.NetworkNano != "2878211" || cost.FundingNano != funding {
		t.Fatal("independent change", cost.RecipientTx, cost.Atoms, cost.NetworkNano, cost.FundingNano, err)
	}
	t.Logf("change=%s atoms=%s network=%s funding=%s", cost.RecipientTx, cost.Atoms, cost.NetworkNano, cost.FundingNano)
	refundTx, atoms, network, storage := "3bf8d6d79f83b7eea556d1df6409db34eea8e243b076ef1722eea865ec28b7cd", "2000000", "2888825", "6581"
	if combined {
		refundTx, atoms, network, storage = "6459cd4b1d3b5c4a5bc1865bedb91896d036cc047fec4ec72280934fb4bcbddd", "16000", "2884615", "5439"
	}
	var refund struct {
		Attempt struct {
			Seqno, ValidUntil           uint32
			JettonAtoms, SentNano       int64
			BodyHash, PlatformSignature string
		}
	}
	data, err := os.ReadFile("testdata/" + prefix + "-refund.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &refund); err != nil {
		t.Fatal(err)
	}
	a := refund.Attempt
	plan := chainassets.TONMerchantReturn{FullUSDTRefund: true, JettonAtoms: a.JettonAtoms, SentNano: a.SentNano, Seqno: a.Seqno, ValidUntil: a.ValidUntil}
	_, hash, _, err = plan.Signed(q, nil, a.PlatformSignature)
	if err != nil || hash != a.BodyHash {
		t.Fatal("original Jetton refund signature", err)
	}
	proof, err = node.ReadTONJettonWithdrawalEvidence(ctx, hash, relay.Sender)
	if err != nil {
		t.Fatal(err)
	}
	cost, err = VerifyTONMerchantJettonReturn(ctx, node, q, plan, hash, &proof)
	if err != nil || cost.RecipientTx != refundTx || cost.Atoms != atoms || cost.NetworkNano != network || cost.FundingNano != "0" || cost.PlatformStorageNano != storage {
		t.Fatal("principal refund", cost, err)
	}
	t.Logf("refund=%s atoms=%s network=%s funding=%s", cost.RecipientTx, cost.Atoms, cost.NetworkNano, cost.FundingNano)
}

// The balance debit and both fee budgets are bound by the original W5 order signature.
func TestLiveMerchantCombinedTONRefundHistory(t *testing.T) {
	url := os.Getenv("DEXWALLET_TEST_TON_REFUND_RPC")
	if url == "" {
		t.Skip("explicit read-only TON Testnet archive required")
	}
	node, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: url}}, Timeout: 30 * time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	var p struct {
		Original                                                                              chainassets.DepositPreview
		UserSignature, OrderSignature, PlatformSignature, AuthHash, DispatchHash, ReceiveHash string
	}
	data, err := os.ReadFile("testdata/ton-combined-signing.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	q := p.Original
	authorization, err := q.BindTONDeposit(p.UserSignature, p.OrderSignature)
	if err != nil || authorization.AuthHash != p.AuthHash || q.CombinedBalanceUSD != "3.00" || q.TargetUSD != "9.50" {
		t.Fatal("original authorization", err)
	}
	u, _ := hex.DecodeString(p.UserSignature)
	platform, _ := hex.DecodeString(p.PlatformSignature)
	r, err := q.TONRelay(u, platform)
	if err != nil || r.DispatchHash != p.DispatchHash {
		t.Fatal("original W5 dispatch", err)
	}
	ctx := context.Background()
	proof, err := node.ReadTONDepositEvidence(ctx, r.DispatchHash)
	if err != nil {
		t.Fatal(err)
	}
	receipt, fees, err := VerifyTONDeposit(proof, r)
	if err != nil || receipt.Transaction.Signature != p.ReceiveHash || receipt.Event.Atoms != "8848675" || fees.String() != "1275917" || receipt.PlatformStorageNano != 27256 {
		t.Fatal("original combined TON payment", receipt.Transaction.Signature, fees, err)
	}
	change := TONSentRequest{Sender: r.Recipient, Recipient: r.Sender, Atoms: "29", BodyHash: "0a782cf2e9d314327f2aafb76beabdf44bb5aee486d4b27b7a8e53d710f7532a"}
	evidence, err := node.ReadTONSendEvidence(ctx, chainassets.TONTestnet, change.BodyHash)
	if err != nil {
		t.Fatal(err)
	}
	costs, err := VerifyTONMerchantReturn(change, evidence)
	if err != nil || costs.RecipientTx != "36183822a340c06043f5f2435f22b5502ccf9a63a6a363390fd80a6b22b8c786" || costs.RecipientGainNano != "27" || costs.SentNano != "29" {
		t.Fatal("original change", costs, err)
	}
	var archive struct {
		Attempt struct {
			Seqno, ValidUntil           uint32
			SentNano                    int64
			BodyHash, PlatformSignature string
		}
	}
	data, err = os.ReadFile("testdata/ton-combined-refund.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &archive); err != nil {
		t.Fatal(err)
	}
	a := archive.Attempt
	plan := chainassets.TONMerchantReturn{Seqno: a.Seqno, ValidUntil: a.ValidUntil, SentNano: a.SentNano}
	_, hash, _, err := plan.Signed(q, nil, a.PlatformSignature)
	if err != nil || hash != a.BodyHash || hash == change.BodyHash {
		t.Fatal("independent refund signature", err)
	}
	evidence, err = node.ReadTONSendEvidence(ctx, chainassets.TONTestnet, hash)
	if err != nil {
		t.Fatal(err)
	}
	req := TONSentRequest{Sender: r.Recipient, Recipient: r.Sender, Atoms: strconv.FormatInt(a.SentNano, 10), BodyHash: hash}
	refund, err := VerifyTONMerchantReturnAttempt(req, evidence, q, plan)
	if err != nil || refund.RecipientTx != "9a9120550159ed81bb63f7d4a09c0d11e423b27e396100afae93bdb73a758202" ||
		refund.RecipientGainNano != "7600014" || refund.ChargeableNano != "512469" || refund.RecipientFeeNano != "40765" || refund.StorageNano != "4364" {
		t.Fatal("combined refund", refund, err)
	}
	t.Logf("payment %s, change %s, refund %s", p.ReceiveHash, costs.RecipientTx, refund.RecipientTx)
}
