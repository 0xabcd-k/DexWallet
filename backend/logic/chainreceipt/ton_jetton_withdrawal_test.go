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
