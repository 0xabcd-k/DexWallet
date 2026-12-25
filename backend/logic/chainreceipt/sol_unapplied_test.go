package chainreceipt

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"

	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
)

func TestSOLUnappliedEvidence(t *testing.T) {
	req, source := fixture(t, false)
	mutate(&source.proof.Transaction, func(m map[string]any) {
		m["blockTime"] = 100
		tx := m["transaction"].(map[string]any)
		tx["signatures"] = []string{req.Signature}
		msg := tx["message"].(map[string]any)
		msg["accountKeys"] = msg["accountKeys"].([]any)[1:]
		meta := m["meta"].(map[string]any)
		meta["preBalances"] = []int{31000, 2000, 1}
		meta["postBalances"] = []int{20000, 3000, 1}
	})
	receipt, err := NewVerifier(source).Verify(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	q := model.ChainReceiveRequest{Purpose: ReceiveMerchantPayment, AssetId: req.AssetID, PayerOwner: sender, AmountAtoms: req.Atoms, OpensAt: 90, ExpiresAt: 101, MatchedEventId: sql.NullInt64{Valid: true, Int64: 1}}
	kind := func(q model.ChainReceiveRequest, id int64, feePayer string) string {
		raw, err := json.Marshal(source.proof)
		if err != nil {
			t.Fatal(err)
		}
		return SOLUnappliedKind(&q, id, SingleUseAddress, feePayer, req.Signature, receipt.Transaction.Slot, string(raw), receipt.Event)
	}
	if kind(q, 2, sender) != RefundDuplicate || kind(q, 1, sender) != "" || kind(q, 2, payer) != "" {
		t.Fatal("duplicate eligibility")
	}
	q.AmountAtoms = "900"
	if kind(q, 2, sender) != "" {
		t.Fatal("different amount treated as duplicate")
	}
	q.ExpiresAt = 100
	if kind(q, 2, sender) != RefundLate || kind(q, 1, sender) != "" {
		t.Fatal("expiry and existing assignment")
	}
	q.MatchedEventId = sql.NullInt64{}
	if kind(q, 2, sender) != RefundLate {
		t.Fatal("expiry requires no earlier assignment")
	}
	q.PayerOwner = payer
	if kind(q, 2, sender) != "" {
		t.Fatal("wrong payer")
	}
	q.PayerOwner = sender
	mutate(&source.proof.Transaction, func(m map[string]any) { m["meta"].(map[string]any)["postBalances"] = []int{20000, 2999, 1} })
	if kind(q, 2, sender) != "" {
		t.Fatal("inconsistent credit")
	}
}
