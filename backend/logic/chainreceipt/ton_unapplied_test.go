package chainreceipt

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
)

// Replay captured Testnet transactions against independent merchant requests.
// The stored proof, including the parent and forwarded comment, stays intact.
func TestTONUnappliedEvidence(t *testing.T) {
	for _, name := range []string{"ton-collection-native", "ton-collection-jetton"} {
		t.Run(name, func(t *testing.T) {
			f, _ := tonSample(t, name)
			tx, ev := f.Receipt.Transaction, f.Receipt.Event
			if ev.Kind == TONJetton {
				// The earlier catalog used the friendly spelling of the same master.
				ev.AssetID = chainassets.TONDepositTestUSDT
			}
			raw, err := json.Marshal(f.Evidence)
			if err != nil {
				t.Fatal(err)
			}
			received, memo, err := ReceiveEvidence(EventKey{Network: tx.Network, Kind: ev.Kind}, string(raw), TONMemo)
			if err != nil {
				t.Fatal(err)
			}
			q := model.ChainReceiveRequest{Purpose: ReceiveMerchantPayment, PayerOwner: ev.SourceOwner, AssetId: ev.AssetID, AmountAtoms: ev.Atoms,
				OpensAt: received, ExpiresAt: received + 1, PaymentReference: memo, MatchedEventId: sql.NullInt64{Int64: 1, Valid: true}}
			classify := func(id int64, route string, proof []byte) string {
				return UnappliedKind(tx.Network, &q, id, route, tx.FeePayer, tx.Signature, tx.Slot, string(proof), ev)
			}
			if classify(2, TONMemo, raw) != RefundDuplicate || classify(1, TONMemo, raw) != "" {
				t.Fatal("incorrect duplicate assignment")
			}
			q.AmountAtoms = "1"
			if classify(2, TONMemo, raw) != "" {
				t.Fatal("unequal duplicate")
			}
			q.OpensAt, q.ExpiresAt = received-1, received
			if classify(2, TONMemo, raw) != RefundLate || classify(1, TONMemo, raw) != "" {
				t.Fatal("incorrect expiry boundary")
			}
			q.PaymentReference = ""
			if classify(2, SingleUseAddress, raw) != "" || classify(2, TONMemo, raw) != "" {
				t.Fatal("ignored payment reference")
			}
			q.PaymentReference = memo
			f.Evidence.Parent = nil
			missing, err := json.Marshal(f.Evidence)
			if err != nil {
				t.Fatal(err)
			}
			if classify(2, TONMemo, missing) != "" {
				t.Fatal("accepted without original transfer")
			}
		})
	}
}
