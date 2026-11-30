package chainreceipt

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func TestFinalizedFailedSolanaTransfer(t *testing.T) {
	raw, err := os.ReadFile("testdata/sol-failed-native.json")
	if err != nil {
		t.Fatal(err)
	}
	var evidence chainassets.SolanaEvidence
	if err = json.Unmarshal(raw, &evidence); err != nil {
		t.Fatal(err)
	}
	r := Request{Network: chainassets.SolanaDevnet, AssetID: chainassets.SolanaDevnetSOL, Recipient: "8TvEi1cXCtMdkYdTruvxUNQNqBXyCkeiUMcFBUZYbH9r", Atoms: "1", Signature: "4XiXjhvMfwj9v1TLZaheorDWX35DN12mhFYoa6sGKom2t9ptgkzw1ioQ2K5ayzFqsM9s3GfLZxyDZHGjFs4R2eWy"}
	const payer = "DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN"
	const block = "EounZ2RdTEvY6H4nmKW9XNyAwDUfnTHnPfmfTT66q2VZ"
	var f *SolanaPayoutFailure
	if !errors.As(verifyFailedSolanaPayout(r, payer, block, evidence), &f) || f.Facts().Fee != 5000 || f.Facts().Slot != 527602972 {
		t.Fatal(f)
	}
	for _, tc := range []struct {
		name  string
		alter func(map[string]any, map[string]any)
	}{
		{"unfinalized", func(tx, st map[string]any) { st["confirmationStatus"] = "confirmed" }},
		{"conflicting failure", func(tx, st map[string]any) { st["err"] = "AccountNotFound" }},
		{"wrong signature", func(tx, st map[string]any) {
			tx["transaction"].(map[string]any)["signatures"].([]any)[0] = payer
		}},
		{"missing fee", func(tx, st map[string]any) { delete(tx["meta"].(map[string]any), "fee") }},
		{"funds arrived", func(tx, st map[string]any) { tx["meta"].(map[string]any)["postBalances"].([]any)[1] = 1 }},
		{"sender debit mismatch", func(tx, st map[string]any) { tx["meta"].(map[string]any)["preBalances"].([]any)[0] = 5555 }},
		{"null balance", func(tx, st map[string]any) { tx["meta"].(map[string]any)["preBalances"].([]any)[1] = nil }},
		{"wrong attempted amount", func(tx, st map[string]any) {
			msg := tx["transaction"].(map[string]any)["message"].(map[string]any)
			msg["instructions"].([]any)[0].(map[string]any)["parsed"].(map[string]any)["info"].(map[string]any)["lamports"] = 2
		}},
		{"wrong blockhash", func(tx, st map[string]any) {
			tx["transaction"].(map[string]any)["message"].(map[string]any)["recentBlockhash"] = payer
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tx, st map[string]any
			if json.Unmarshal(evidence.Transaction, &tx) != nil || json.Unmarshal(evidence.Status, &st) != nil {
				t.Fatal("fixture")
			}
			tc.alter(tx, st["value"].([]any)[0].(map[string]any))
			traw, _ := json.Marshal(tx)
			sraw, _ := json.Marshal(st)
			err := verifyFailedSolanaPayout(r, payer, block, chainassets.SolanaEvidence{Transaction: traw, Status: sraw})
			if err == nil || errors.As(err, &f) {
				t.Fatal("accepted failure", err)
			}
		})
	}
}

func TestFailedWithdrawalRollsBackATACreation(t *testing.T) {
	raw, err := os.ReadFile("testdata/spl-payout-usdc-new.json")
	if err != nil {
		t.Fatal(err)
	}
	var sample struct {
		Intent   struct{ Sender, Recipient, Signature, Blockhash, AssetID, TokenAtoms string }
		Evidence chainassets.SolanaEvidence
	}
	if err = json.Unmarshal(raw, &sample); err != nil {
		t.Fatal(err)
	}
	p := sample.Intent
	var tx, status map[string]any
	if err = json.Unmarshal(sample.Evidence.Transaction, &tx); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(sample.Evidence.Status, &status); err != nil {
		t.Fatal(err)
	}
	meta := tx["meta"].(map[string]any)
	reverted := map[string]any{"InstructionError": []any{1, map[string]any{"Custom": 1}}}
	meta["err"] = reverted
	status["value"].([]any)[0].(map[string]any)["err"] = reverted
	pre := meta["preBalances"].([]any)
	pre[1] = float64(100) // Someone already sent SOL to the PDA before token initialization.
	post := append([]any(nil), pre...)
	post[0] = pre[0].(float64) - meta["fee"].(float64)
	meta["postBalances"] = post
	meta["postTokenBalances"] = meta["preTokenBalances"]
	st, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Network: chainassets.SolanaDevnet, AssetID: p.AssetID, Signature: p.Signature, Recipient: p.Recipient, Atoms: p.TokenAtoms, Instruction: 1}
	verify := func() error {
		raw, err := json.Marshal(tx)
		if err != nil {
			t.Fatal(err)
		}
		return verifyFailedSolanaPayout(req, p.Sender, p.Blockhash, chainassets.SolanaEvidence{Transaction: raw, Status: st})
	}
	var proof *SolanaPayoutFailure
	if err := verify(); !errors.As(err, &proof) || proof.Facts().Fee != 5000 {
		t.Fatal("missing evidence of gas-only loss", err)
	}
	post[1] = float64(101)
	if err := verify(); !errors.Is(err, ErrInvalidEvidence) {
		t.Fatal("accepted an unexplained SOL credit", err)
	}
}
