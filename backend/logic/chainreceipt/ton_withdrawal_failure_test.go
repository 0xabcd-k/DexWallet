package chainreceipt

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func TestTONWithdrawalFailureEvidence(t *testing.T) {
	var f struct {
		Intent struct {
			Sender, Recipient, Atoms, BodyHash string
			Seqno, ValidUntil                  uint32
		}
		Wallet struct {
			PublicKey   []byte
			SubwalletID uint32
		}
		Evidence chainassets.TONEvidence
	}
	raw, err := os.ReadFile("testdata/ton-withdrawal-skipped.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	r := TONSentRequest{f.Intent.Sender, f.Intent.Recipient, f.Intent.Atoms, f.Intent.BodyHash}
	w := TONWithdrawalWallet{f.Wallet.PublicKey, f.Wallet.SubwalletID, f.Intent.Seqno, f.Intent.ValidUntil}
	check := func(r TONSentRequest, w TONWithdrawalWallet, e chainassets.TONEvidence) error {
		tx, err := tonOneTransaction(e.Parent)
		if err != nil {
			return err
		}
		return verifyTONWithdrawalFailure(r, w, e, tx)
	}
	var failed *TONWithdrawalFailure
	if err = check(r, w, f.Evidence); !errors.As(err, &failed) || failed.Facts().MasterchainSeqno != 101300805 || failed.Facts().FeeNano != "321602" || failed.Facts().StorageNano != "51" || !failed.Facts().PlatformShortfall {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		edit func(map[string]any)
	}{
		{"seqno not consumed", func(tx map[string]any) {
			tx["account_state_after"].(map[string]any)["data_hash"] = tx["account_state_before"].(map[string]any)["data_hash"]
		}},
		{"nonfinal", func(tx map[string]any) { tx["finality"] = "pending" }},
		{"emulated", func(tx map[string]any) { tx["emulated"] = true }},
		{"fees do not explain loss", func(tx map[string]any) { tx["total_fees"] = "321652" }},
		{"absent out messages", func(tx map[string]any) { delete(tx, "out_msgs") }},
		{"missing action counters", func(tx map[string]any) {
			delete(tx["description"].(map[string]any)["action"].(map[string]any), "tot_actions")
		}},
		{"different wallet code", func(tx map[string]any) { tx["account_state_before"].(map[string]any)["code_hash"] = tx["hash"] }},
	} {
		t.Run(test.name, func(t *testing.T) {
			copy := f.Evidence
			editTON(&copy.Parent, test.edit)
			if err := check(r, w, copy); err == nil || errors.As(err, &failed) {
				t.Fatal("accepted invalid failure", err)
			}
		})
	}
	for _, mutate := range []func(*TONSentRequest, *TONWithdrawalWallet, *chainassets.TONEvidence){
		func(q *TONSentRequest, _ *TONWithdrawalWallet, _ *chainassets.TONEvidence) { q.Atoms = "50000001" },
		func(_ *TONSentRequest, k *TONWithdrawalWallet, _ *chainassets.TONEvidence) { k.Seqno++ },
		func(_ *TONSentRequest, _ *TONWithdrawalWallet, e *chainassets.TONEvidence) {
			e.Block = tonWithdrawalSamples(t)["fresh"].Evidence.Block
		},
		func(_ *TONSentRequest, _ *TONWithdrawalWallet, e *chainassets.TONEvidence) {
			e.Transaction = tonWithdrawalSamples(t)["active"].Evidence.Transaction
		},
	} {
		request, key, e := r, w, f.Evidence
		mutate(&request, &key, &e)
		if err := check(request, key, e); err == nil || errors.As(err, &failed) {
			t.Fatal("accepted mismatched withdrawal", err)
		}
	}
}

func TestSkippedJettonRequiresOriginalTransfer(t *testing.T) {
	var f struct {
		Intent struct {
			Sender, Recipient, Atoms, BodyHash, AssetID string
			Seqno, ValidUntil                           uint32
			Jetton                                      struct{ Master, Wallet, AttachTON, ForwardTON, QueryID string }
		}
		Wallet struct {
			PublicKey   []byte
			SubwalletID uint32
		}
		Evidence chainassets.TONEvidence
	}
	raw, err := os.ReadFile("testdata/ton-jetton-withdrawal-skipped.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	i := f.Intent
	r := TONJettonSentRequest{TONSentRequest: TONSentRequest{i.Sender, i.Recipient, i.Atoms, i.BodyHash}, AssetID: i.AssetID, Master: i.Jetton.Master, Wallet: i.Jetton.Wallet, AttachTON: i.Jetton.AttachTON, ForwardTON: i.Jetton.ForwardTON, QueryID: i.Jetton.QueryID}
	w := TONWithdrawalWallet{f.Wallet.PublicKey, f.Wallet.SubwalletID, i.Seqno, i.ValidUntil}
	tx, err := tonOneTransaction(f.Evidence.Dispatch)
	if err != nil {
		t.Fatal(err)
	}
	var failure *TONWithdrawalFailure
	if err := verifySkippedJetton(r, w, f.Evidence, tx); !errors.As(err, &failure) || failure.Facts().AssetID != r.AssetID {
		t.Fatal(err)
	}
	for _, change := range []string{"query", "recipient", "amount", "wallet", "master", "attachment", "seqno", "child", "native payment"} {
		t.Run(change, func(t *testing.T) {
			q, k, e := r, w, f.Evidence
			switch change {
			case "query":
				q.QueryID = "123"
			case "recipient":
				q.Recipient = q.Sender
			case "amount":
				q.Atoms = "1"
			case "wallet":
				q.Wallet = q.Recipient
			case "master":
				q.Master = q.Recipient
			case "attachment":
				q.AttachTON = "1"
			case "seqno":
				k.Seqno++
			case "child":
				e.Parent = e.Dispatch
			case "native payment":
				e.Parent = e.Dispatch
				if err := verifyTONWithdrawalFailure(q.TONSentRequest, k, e, tx); errors.As(err, &failure) {
					t.Fatal("Jetton signature accepted as native transfer")
				}
				return
			}
			err := verifySkippedJetton(q, k, e, tx)
			if err == nil || errors.As(err, &failure) {
				t.Fatal("mismatched proof", err)
			}
		})
	}
}
