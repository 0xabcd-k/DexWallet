package chainreceipt

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
)

// Only explicit absence from both history queries may cause an original-message replay.
var ErrSolanaSignatureAbsent = errors.New("Solana signature absent from transaction and status history")

func (s *Service) originalSolanaEvidence(ctx context.Context, r Request) (chainassets.SolanaEvidence, error) {
	// A receipt may already have committed before the payout marker. Recheck the
	// stored evidence against the exact authorized shape before contacting a node.
	var evidence chainassets.SolanaEvidence
	saved, err := model.NewChainObservedTransactionModel(s.conn).FindOneByNetworkSignature(ctx, r.Network, r.Signature)
	switch {
	case err == nil:
		err = json.Unmarshal([]byte(saved.EvidenceJson), &evidence)
		if err == nil && (len(evidence.Transaction) == 0 || null(evidence.Transaction)) {
			return chainassets.SolanaEvidence{}, bad("stored Solana payout transaction missing")
		}
	case errors.Is(err, model.ErrNotFound):
		evidence, err = s.verifier.source.ReadSolanaEvidence(ctx, r.Network, r.Signature)
	}
	if err != nil {
		return chainassets.SolanaEvidence{}, err
	}
	if null(evidence.Transaction) {
		var status statusResponse
		if json.Unmarshal(evidence.Status, &status) != nil || status.Context.Slot <= 0 || len(status.Value) != 1 {
			return chainassets.SolanaEvidence{}, bad("invalid Solana payout status history")
		}
		if status.Value[0] == nil {
			return chainassets.SolanaEvidence{}, ErrSolanaSignatureAbsent
		}
		// A node knows this signature, but has not returned the finalized transaction.
		return chainassets.SolanaEvidence{}, ErrUnconfirmed
	}
	return evidence, nil
}
func (s *Service) RecordSolanaPayout(ctx context.Context, r Request, sender, blockhash string) (Stored, error) {
	if r.Network != chainassets.SolanaDevnet || r.Instruction != 0 || r.AssetID != r.Network+":sol" || !key(sender, 32) || !key(blockhash, 32) || !key(r.Signature, 64) || !key(r.Recipient, 32) || !atoms(r.Atoms) {
		return Stored{}, ErrInvalidRequest
	}

	evidence, err := s.originalSolanaEvidence(ctx, r)
	if err != nil {
		return Stored{}, err
	}
	asset, err := s.verifier.solanaAsset(r)
	if err != nil {
		return Stored{}, err
	}
	receipt, err := verify(r, asset, evidence)
	if errors.Is(err, ErrExecutionFailed) {
		return Stored{}, verifyFailedSolanaPayout(r, sender, blockhash, evidence)
	}
	if err != nil {
		return Stored{}, err
	}
	var tx struct {
		Version json.RawMessage
		Meta    struct {
			PreBalances, PostBalances []uint64
			Fee                       uint64
		}
		Transaction struct {
			Signatures []string
			Message    struct {
				RecentBlockhash string
				AccountKeys     []account
				Instructions    []json.RawMessage
			}
		}
	}
	if err = json.Unmarshal(evidence.Transaction, &tx); err != nil {
		return Stored{}, err
	}
	msg := tx.Transaction.Message
	if string(tx.Version) != `"legacy"` || len(tx.Transaction.Signatures) != 1 || len(msg.AccountKeys) != 3 || len(msg.Instructions) != 1 ||
		msg.RecentBlockhash != blockhash || msg.AccountKeys[1].Pubkey != r.Recipient || msg.AccountKeys[2].Pubkey != SystemProgram || msg.AccountKeys[2].Writable ||
		receipt.Transaction.FeePayer != sender || receipt.Event.SourceOwner != sender {
		return Stored{}, bad("finalized payout differs from signed single SOL transfer")
	}
	// For this single SystemProgram transfer the only changes are the recipient's
	// credit and the sender's debit for that credit plus the actual network fee.
	pre, post := tx.Meta.PreBalances, tx.Meta.PostBalances
	amount, err := strconv.ParseUint(r.Atoms, 10, 64)
	if err != nil || len(pre) != 3 || len(post) != 3 || post[0] > pre[0] || post[1] < pre[1] || post[1]-pre[1] != amount ||
		pre[0]-post[0] < amount || pre[0]-post[0]-amount != tx.Meta.Fee || post[2] != pre[2] {
		return Stored{}, bad("SOL payout balance changes differ from net transfer and network fee")
	}
	return s.record(ctx, receipt)
}

// RecordSolanaTokenPayout returns SOL actually supplied to the destination ATA.
// The receipt and the intent may commit separately. Rechecking stored evidence
// gives the same funding amount if a process stops between those commits.
func (s *Service) RecordSolanaTokenPayout(ctx context.Context, r Request, sender, blockhash, mint string) (Stored, int64, error) {
	if r.Network != chainassets.SolanaDevnet || (r.Instruction != 0 && r.Instruction != 1) || !key(blockhash, 32) || !key(r.Signature, 64) {
		return Stored{}, 0, ErrInvalidRequest
	}
	asset, err := s.verifier.solanaAsset(r)
	if err != nil {
		return Stored{}, 0, err
	}
	return s.recordSolanaTokenPayout(ctx, r, sender, blockhash, mint, asset, r.AssetID == chainassets.SolanaDevnetUSDC && r.Instruction == 0)
}

// RecordWithdrawalTokenPayout verifies a previously signed order even when its
// test mint was retired. The caller has checked the signature and its persisted order link.
func (s *Service) RecordWithdrawalTokenPayout(ctx context.Context, r Request, sender, blockhash, mint string) (Stored, int64, error) {
	expected, ok := chainassets.SolanaTokenMint(r.AssetID)
	if !ok || mint != expected || r.Network != chainassets.SolanaDevnet || (r.Instruction != 0 && r.Instruction != 1) || !key(blockhash, 32) || !key(r.Signature, 64) {
		return Stored{}, 0, ErrInvalidRequest
	}
	asset := chainassets.Asset{ID: r.AssetID, Contract: mint, Decimals: solanaspl.Decimals}
	return s.recordSolanaTokenPayout(ctx, r, sender, blockhash, mint, asset, true)
}
func (s *Service) recordSolanaTokenPayout(ctx context.Context, r Request, sender, blockhash, mint string, asset chainassets.Asset, verifyFailure bool) (Stored, int64, error) {
	if asset.Contract != mint || mint == "" || asset.Decimals != solanaspl.Decimals {
		return Stored{}, 0, ErrInvalidRequest
	}
	transfer, err := solanaspl.New(sender, r.Recipient, mint, r.Atoms, r.Instruction == 1)
	if err != nil {
		return Stored{}, 0, err
	}
	evidence, err := s.originalSolanaEvidence(ctx, r)
	if err != nil {
		return Stored{}, 0, err
	}
	receipt, err := verify(r, asset, evidence)
	if verifyFailure && errors.Is(err, ErrExecutionFailed) {
		return Stored{}, 0, verifyFailedSolanaPayout(r, sender, blockhash, evidence)
	}
	if err != nil {
		return Stored{}, 0, err
	}
	funding, err := verifySPLPayout(transfer, receipt, blockhash, evidence.Transaction)
	if err != nil {
		return Stored{}, 0, err
	}
	stored, err := s.record(ctx, receipt)
	return stored, funding, err
}
