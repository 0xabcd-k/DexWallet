package chainreceipt

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// SolanaPayoutFailure is evidence of a finalized, unsuccessful single SOL transfer.
// It is never recorded as an incoming transfer event.
type SolanaPayoutFailure struct {
	facts        SolanaFailureFacts
	evidenceJSON string
}

type SolanaFailureFacts struct {
	Signature, Sender, Recipient, Atoms, Blockhash string
	Slot                                           int64
	Fee                                            uint64
}

// Facts returns a copy. Only the verifier can construct a non-empty proof.
func (f *SolanaPayoutFailure) Facts() SolanaFailureFacts { return f.facts }
func (f *SolanaPayoutFailure) EvidenceJSON() string      { return f.evidenceJSON }
func (f *SolanaPayoutFailure) Error() string {
	return "finalized SOL payout failed: " + f.facts.Signature
}
func (f *SolanaPayoutFailure) Unwrap() error { return ErrExecutionFailed }

func matchingSolanaError(a, b json.RawMessage) bool {
	parse := func(raw json.RawMessage) any {
		var v any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if d.Decode(&v) != nil {
			return nil
		}
		switch x := v.(type) {
		case string:
			if x != "" {
				return x
			}
		case map[string]any:
			if len(x) == 1 {
				for key := range x {
					if key != "" {
						return x
					}
				}
			}
		}
		return nil
	}
	v := parse(a)
	return v != nil && reflect.DeepEqual(v, parse(b))
}

// confirmedSolanaTransaction already checked the original signature, slot and finality.
func verifyFailedSolanaPayout(r Request, sender, blockhash string, proof chainassets.SolanaEvidence) error {
	tx, err := confirmedSolanaTransaction(r.Signature, proof)
	if err != ErrExecutionFailed {
		return bad("expected finalized original payout failure")
	}
	var meta struct {
		Meta        struct{ PreBalances, PostBalances []*uint64 }
		Transaction struct {
			Message struct{ RecentBlockhash string }
		}
	}
	var status statusResponse
	if json.Unmarshal(proof.Transaction, &meta) != nil || json.Unmarshal(proof.Status, &status) != nil || !matchingSolanaError(tx.Meta.Err, status.Value[0].Err) {
		return bad("conflicting or incomplete Solana failure")
	}
	msg := tx.Transaction.Message
	if string(tx.Version) != `"legacy"` || len(tx.Transaction.Signatures) != 1 || meta.Transaction.Message.RecentBlockhash != blockhash ||
		len(msg.AccountKeys) != 3 || msg.AccountKeys[0] != (account{Pubkey: sender, Signer: true, Writable: true}) || msg.AccountKeys[1] != (account{Pubkey: r.Recipient, Writable: true}) || msg.AccountKeys[2] != (account{Pubkey: SystemProgram}) || sender == r.Recipient ||
		len(msg.Instructions) != 1 || msg.Instructions[0].ProgramID != SystemProgram {
		return bad("failed transaction differs from original SOL message")
	}
	var ix parsedTransfer
	if json.Unmarshal(msg.Instructions[0].Parsed, &ix) != nil || ix.Type != "transfer" || ix.Info.Source != sender || ix.Info.Destination != r.Recipient || ix.Info.Lamports == nil || strconv.FormatUint(*ix.Info.Lamports, 10) != r.Atoms {
		return bad("failed transfer instruction differs from withdrawal")
	}
	pre, post := meta.Meta.PreBalances, meta.Meta.PostBalances
	if len(pre) != 3 || len(post) != 3 {
		return bad("missing failed payout balance evidence")
	}
	for i := range pre {
		if pre[i] == nil || post[i] == nil {
			return bad("missing failed payout balance")
		}
	}
	if *pre[0] < *post[0] || *pre[0]-*post[0] != *tx.Meta.Fee || *pre[1] != *post[1] || *pre[2] != *post[2] {
		return bad("failed transfer did not debit only the network fee")
	}
	raw, err := json.Marshal(proof)
	if err != nil {
		return err
	}
	return &SolanaPayoutFailure{facts: SolanaFailureFacts{Signature: r.Signature, Sender: sender, Recipient: r.Recipient, Atoms: r.Atoms, Blockhash: blockhash, Slot: tx.Slot, Fee: *tx.Meta.Fee}, evidenceJSON: string(raw)}
}
