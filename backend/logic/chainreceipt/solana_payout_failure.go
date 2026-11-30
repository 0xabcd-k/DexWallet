package chainreceipt

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// SolanaPayoutFailure is evidence of a finalized, unsuccessful single native or SPL token transfer.
// It is never recorded as an incoming transfer event.
type SolanaPayoutFailure struct {
	facts        SolanaFailureFacts
	evidenceJSON string
}

type SolanaFailureFacts struct {
	AssetID, Signature, Sender, Recipient, Atoms, Blockhash string
	Slot                                                    int64
	Fee                                                     uint64
}

// Facts returns a copy. Only the verifier can construct a non-empty proof.
func (f *SolanaPayoutFailure) Facts() SolanaFailureFacts { return f.facts }
func (f *SolanaPayoutFailure) EvidenceJSON() string      { return f.evidenceJSON }
func (f *SolanaPayoutFailure) Error() string {
	return "finalized Solana payout failed: " + f.facts.Signature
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
	if string(tx.Version) != `"legacy"` || len(tx.Transaction.Signatures) != 1 || meta.Transaction.Message.RecentBlockhash != blockhash || (r.Instruction != 0 && r.Instruction != 1) || len(msg.Instructions) != 1+r.Instruction || sender == r.Recipient {
		return bad("failed transaction differs from original message")
	}
	pre, post := meta.Meta.PreBalances, meta.Meta.PostBalances
	if len(pre) != len(msg.AccountKeys) || len(post) != len(pre) || len(pre) == 0 {
		return bad("missing payout balances")
	}
	for i := range pre {
		if pre[i] == nil || post[i] == nil || (i != 0 && *pre[i] != *post[i]) {
			return bad("unexpected failed payout balance change")
		}
	}
	if *pre[0] < *post[0] || *pre[0]-*post[0] != *tx.Meta.Fee {
		return bad("failed payout did not debit only the network fee")
	}
	var ix parsedTransfer
	if json.Unmarshal(msg.Instructions[r.Instruction].Parsed, &ix) != nil {
		return bad("invalid payout instruction")
	}
	switch r.AssetID {
	case chainassets.SolanaDevnetSOL:
		if r.Instruction != 0 || len(msg.AccountKeys) != 3 || msg.AccountKeys[0] != (account{Pubkey: sender, Signer: true, Writable: true}) || msg.AccountKeys[1] != (account{Pubkey: r.Recipient, Writable: true}) || msg.AccountKeys[2] != (account{Pubkey: SystemProgram}) || msg.Instructions[0].ProgramID != SystemProgram || ix.Type != "transfer" || ix.Info.Source != sender || ix.Info.Destination != r.Recipient || ix.Info.Lamports == nil || strconv.FormatUint(*ix.Info.Lamports, 10) != r.Atoms {
			return bad("failed native instruction differs from withdrawal")
		}
	default:
		mint, ok := chainassets.SolanaTokenMint(r.AssetID)
		if !ok {
			return ErrUnsupported
		}
		t, err := solanaspl.New(sender, r.Recipient, mint, r.Atoms, r.Instruction == 1)
		if err != nil {
			return bad("invalid SPL token withdrawal identity")
		}
		if t.CreateATA && !validPayoutATACreation(t, msg.Instructions[0]) {
			return bad("failed ATA instruction differs from withdrawal")
		}
		keys := t.Keys()
		if len(msg.AccountKeys) != len(keys) || msg.Instructions[r.Instruction].ProgramID != TokenProgram || ix.Type != "transferChecked" || ix.Info.Authority != sender || ix.Info.Source != t.SourceATA || ix.Info.Destination != t.DestinationATA || ix.Info.Mint != t.Mint || ix.Info.TokenAmount.Decimals != solanaspl.Decimals || ix.Info.TokenAmount.Amount != r.Atoms {
			return bad("failed SPL token instruction differs from withdrawal")
		}
		for i, k := range keys {
			if msg.AccountKeys[i] != (account{Pubkey: k, Signer: i == 0, Writable: i < 3}) {
				return bad("failed SPL token account keys differ")
			}
		}
		if !unchangedWithdrawnTokens(t, pre, tx.Meta.PreTokenBalances, tx.Meta.PostTokenBalances) {
			return bad("failed SPL token balances differ or are missing")
		}
	}
	raw, err := json.Marshal(proof)
	if err != nil {
		return err
	}
	return &SolanaPayoutFailure{facts: SolanaFailureFacts{AssetID: r.AssetID, Signature: r.Signature, Sender: sender, Recipient: r.Recipient, Atoms: r.Atoms, Blockhash: blockhash, Slot: tx.Slot, Fee: *tx.Meta.Fee}, evidenceJSON: string(raw)}
}

// A destination ATA may close between signing and execution. Its missing token
// balance may also belong to a pre-funded PDA in an authorized ATA creation.
func unchangedWithdrawnTokens(t solanaspl.Transfer, lamports []*uint64, pre, post []tokenBalance) bool {
	read := func(rows []tokenBalance) ([2]string, bool) {
		var amounts [2]string
		if rows == nil {
			return amounts, false
		}
		for _, b := range rows {
			if b.AccountIndex == nil {
				return amounts, false
			}
			i := *b.AccountIndex
			if i != 1 && i != 2 {
				return amounts, false
			}
			owner := t.Sender
			if i == 2-t.TransferIndex() {
				owner = t.Recipient
			}
			raw := b.UITokenAmount.Amount
			n, err := strconv.ParseUint(raw, 10, 64)
			if amounts[i-1] != "" || b.Owner != owner || b.ProgramID != TokenProgram || b.Mint != t.Mint || b.UITokenAmount.Decimals != solanaspl.Decimals || err != nil || strconv.FormatUint(n, 10) != raw {
				return amounts, false
			}
			amounts[i-1] = raw
		}
		for i, amount := range amounts {
			if amount == "" && *lamports[i+1] != 0 && !(t.CreateATA && i+1 == 2-t.TransferIndex()) {
				return amounts, false
			}
		}
		return amounts, true
	}
	before, ok := read(pre)
	after, okAfter := read(post)
	return ok && okAfter && before == after
}
