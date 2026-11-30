package chainreceipt

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func TestJettonWithdrawalCosts(t *testing.T) {
	var samples []struct {
		Name     string
		Request  TONJettonSentRequest
		Evidence chainassets.TONEvidence
	}
	raw, err := os.ReadFile("testdata/ton-jetton-withdrawal-cost.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &samples); err != nil || len(samples) != 2 {
		t.Fatal(err)
	}
	for _, s := range samples {
		receipt, c, _, err := verifyJettonWithdrawal(s.Request, s.Evidence)
		if err != nil {
			t.Fatal(s.Name, err)
		}
		wantNetwork, wantFunding, wantStorage := "2771941", "974433", "34"
		if s.Name == "repeat" {
			wantNetwork, wantFunding, wantStorage = "2771953", "0", "27"
		}
		if c.RecipientTx != receipt.Transaction.Signature || c.NetworkNano != wantNetwork || c.FundingNano != wantFunding || c.PlatformStorageNano != wantStorage || c.Atoms != "100000" || c.Evidence() == "" {
			t.Fatal(c.NetworkNano, c.FundingNano, c.PlatformStorageNano)
		}
		t.Run(s.Name, func(t *testing.T) {
			for _, change := range []string{"incomplete", "wrong refund", "wrong balance", "different trace", "foreign terms"} {
				var p struct{ Traces []map[string]any }
				json.Unmarshal(s.Evidence.Trace, &p)
				tr := p.Traces[0]
				req := s.Request
				switch change {
				case "incomplete":
					tr["is_incomplete"] = true
				case "different trace":
					tr["trace_id"] = c.RecipientTx
				case "foreign terms":
					req.BodyHash = c.RecipientTx
				default:
					for _, row := range tr["transactions"].(map[string]any) {
						tx := row.(map[string]any)
						in := tx["in_msg"].(map[string]any)
						if change == "wrong refund" && in["opcode"] == "0xd53276db" {
							in["value"] = "1"
						}
						if change == "wrong balance" && in["opcode"] == "0x178d4519" {
							tx["account_state_after"].(map[string]any)["balance"] = "0"
						}
					}
				}
				e := s.Evidence
				e.Trace, _ = json.Marshal(p)
				_, cost, _, err := verifyJettonWithdrawal(req, e)
				if err == nil || cost.NetworkNano != "" || change == "incomplete" && !errors.Is(err, ErrUnconfirmed) {
					t.Fatal(change, err)
				}
			}
		})
	}
}

func TestJettonInventoryBounceRequiresFinalRefund(t *testing.T) {
	var f struct {
		Intent struct {
			Sender, Recipient, Atoms, BodyHash, AssetID string
			Jetton                                      struct{ Master, Wallet, AttachTON, ForwardTON, QueryID string }
		}
		Evidence chainassets.TONEvidence
	}
	raw, err := os.ReadFile("testdata/ton-jetton-withdrawal-bounce.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	i := f.Intent
	r := TONJettonSentRequest{TONSentRequest: TONSentRequest{i.Sender, i.Recipient, i.Atoms, i.BodyHash}, AssetID: i.AssetID, Master: i.Jetton.Master, Wallet: i.Jetton.Wallet, AttachTON: i.Jetton.AttachTON, ForwardTON: i.Jetton.ForwardTON, QueryID: i.Jetton.QueryID}
	_, _, _, err = verifyJettonWithdrawal(r, f.Evidence)
	var failure *TONWithdrawalFailure
	if !errors.As(err, &failure) || !failure.Facts().PlatformShortfall || failure.Facts().FeeNano != "748404" || failure.Facts().StorageNano != "167" || failure.Facts().MasterchainSeqno != 101321619 {
		t.Fatal(err)
	}
	for _, change := range []string{"pending", "refund not indexed", "unknown contract", "changed token data", "wrong failure", "wrong original amount", "wrong refund balance"} {
		t.Run(change, func(t *testing.T) {
			request, e := r, f.Evidence
			switch change {
			case "refund not indexed":
				e.Transaction = nil
			case "wrong original amount":
				request.Atoms = "81000"
			default:
				var page struct{ Traces []map[string]any }
				if err := json.Unmarshal(e.Trace, &page); err != nil {
					t.Fatal(err)
				}
				tr := page.Traces[0]
				if change == "pending" {
					tr["is_incomplete"] = true
				}
				for _, val := range tr["transactions"].(map[string]any) {
					tx := val.(map[string]any)
					op := tx["in_msg"].(map[string]any)["opcode"]
					after := tx["account_state_after"].(map[string]any)
					if op == "0x0f8a7ea5" {
						switch change {
						case "unknown contract":
							after["code_hash"] = tx["hash"]
						case "changed token data":
							after["data_hash"] = tx["hash"]
						case "wrong failure":
							tx["description"].(map[string]any)["compute_ph"].(map[string]any)["exit_code"] = 48
						}
					}
					if op == "0xffffffff" && change == "wrong refund balance" {
						after["balance"] = "0"
					}
				}
				e.Trace, _ = json.Marshal(page)
			}
			_, cost, _, err := verifyJettonWithdrawal(request, e)
			if err == nil || errors.As(err, &failure) || cost.NetworkNano != "" {
				t.Fatal("accepted unsupported refund", err)
			}
			if (change == "pending" || change == "refund not indexed") && !errors.Is(err, ErrUnconfirmed) {
				t.Fatal("premature decision", err)
			}
		})
	}
}
