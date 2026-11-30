package chainreceipt

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// A separate testnet master lets the test owner lock its receiving wallet.
// Both masters use the pinned stablecoin bytecode; neither can settle the other's order.
func TestJettonRecipientBounce(t *testing.T) {
	var f struct {
		Request    TONJettonSentRequest
		Evidence   chainassets.TONEvidence
		WalletData map[string]map[string]string
	}
	raw, err := os.ReadFile("testdata/ton-jetton-recipient-bounce.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	a := chainassets.Asset{ID: f.Request.AssetID, Contract: f.Request.Master, Decimals: 6, Origin: chainassets.TestFixture}
	_, _, _, err = verifyJettonWithdrawalEvidence(f.Request, a, f.Evidence)
	var failure *TONWithdrawalFailure
	if !errors.As(err, &failure) {
		t.Fatal(err)
	}
	facts := failure.Facts()
	if facts.PlatformShortfall || facts.TONSentRequest != f.Request.TONSentRequest || facts.AssetID != a.ID ||
		facts.FeeNano != "2181341" || facts.StorageNano != "53" || facts.MasterchainSeqno != 101324008 || facts.SenderTx != "89fc4f6f05d136c68f0a70ed26d10305d7ccadc2519b6dec52d51e1b5ee3b12f" {
		t.Fatal(facts)
	}

	// The independent reads before and after broadcast reproduce the state
	// hashes of the matching transactions, including token units and receive lock.
	steps, err := withdrawalTraceSteps(f.Evidence.Trace, facts.SenderTx, facts.MasterchainSeqno)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range steps {
		if step.tx.Account == f.Request.Sender {
			continue
		}
		role, owner, units, lock := "sender", f.Request.Sender, uint64(100000), uint64(0)
		if step.tx.Account != f.Request.Wallet {
			role, owner, units, lock = "recipient", f.Request.Recipient, 1000, 2
		}
		for when, state := range map[string]tonCostState{"before": step.cost.Before, "after": step.cost.After} {
			if state.DataHash == "" {
				continue
			} // Only the intermediate state hash is indexed.
			c, err := tonCell(f.WalletData[when][role])
			if err != nil {
				t.Fatal(err)
			}
			hash, err := tonHash(state.DataHash)
			if err != nil || hex.EncodeToString(c.Hash()) != hash {
				t.Fatal("wallet snapshot differs from transaction", role, when)
			}
			d := c.BeginParse()
			if d.MustLoadUInt(4) != lock || d.MustLoadCoins() != units || d.MustLoadAddr().StringRaw() != owner ||
				d.MustLoadAddr().StringRaw() != f.Request.Master || d.BitsLeft() != 0 || d.RefsNum() != 0 {
				t.Fatal("unexpected archived wallet data", role, when)
			}
		}
	}

	_, _, _, err = verifyJettonWithdrawal(f.Request, f.Evidence)
	if !errors.Is(err, ErrInvalidRequest) {
		t.Fatal("isolated master entered the withdrawal allowlist", err)
	}
	r := f.Request
	r.Master, r.AssetID = chainassets.TONDepositTestMaster, chainassets.TONDepositTestUSDT
	_, _, _, err = verifyJettonWithdrawal(r, f.Evidence)
	if err == nil || errors.As(err, &failure) {
		t.Fatal("isolated transfer settled a project order", err)
	}

	for _, change := range []string{"pending return", "missing return", "unfinalized return", "different token balance", "interleaved transfer", "wrong bounce payload", "unexplained cost", "wrong amount"} {
		t.Run(change, func(t *testing.T) {
			r, e := f.Request, f.Evidence
			var page struct{ Traces []map[string]any }
			if err := json.Unmarshal(e.Trace, &page); err != nil {
				t.Fatal(err)
			}
			tr := page.Traces[0]
			txs := tr["transactions"].(map[string]any)
			for id, v := range txs {
				tx := v.(map[string]any)
				in := tx["in_msg"].(map[string]any)
				if in["opcode"] != "0xffffffff" {
					continue
				}
				switch change {
				case "pending return":
					tr["trace_info"].(map[string]any)["pending_messages"] = 1
				case "missing return":
					delete(txs, id)
				case "unfinalized return":
					tx["finality"] = "pending"
				case "different token balance":
					tx["account_state_after"].(map[string]any)["data_hash"] = id
				case "interleaved transfer":
					tx["account_state_before"].(map[string]any)["hash"] = id
				case "wrong bounce payload":
					in["message_content"].(map[string]any)["body"] = "invalid"
				case "unexplained cost":
					tx["account_state_after"].(map[string]any)["balance"] = "1"
				case "wrong amount":
					r.Atoms = "20001"
				}
			}
			trace, err := json.Marshal(page)
			if err != nil {
				t.Fatal(err)
			}
			e.Trace = trace
			_, _, _, err = verifyJettonWithdrawalEvidence(r, a, e)
			if err == nil || errors.As(err, &failure) {
				t.Fatal("accepted an unproven return", err)
			}
			if (change == "pending return" || change == "unfinalized return") && !errors.Is(err, ErrUnconfirmed) {
				t.Fatal(err)
			}
		})
	}
}
