package chainsend

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
)

// Reconcile works after expiry as well: expiry cannot disprove an earlier send.
// The receipt is committed before acceptance. A crash between commits is safe:
// the next call reuses the same immutable receipt and original signed request.
func (s *TON) Reconcile(ctx context.Context, key string, receipts *chainreceipt.TONService) (chainreceipt.TONSentStored, error) {
	r, err := s.store.load(ctx, key)
	if err != nil {
		return chainreceipt.TONSentStored{}, err
	}
	request, err := s.signedRequest(r)
	if err != nil {
		return chainreceipt.TONSentStored{}, err
	}
	var result chainreceipt.TONSentStored
	var bound bool
	if strings.HasPrefix(key, tonWithdrawalPrefix) {
		if err = s.store.conn.QueryRowCtx(ctx, &bound, "SELECT EXISTS(SELECT 1 FROM usd_withdrawal WHERE ton_intent_id=?)", r.Id); err != nil {
			return result, err
		}
		if bound && r.RecoveryState == RecoveryFailed {
			return result, ErrTONWithdrawalFailed
		}
		if bound && (s.settleWithdrawal == nil || s.failWithdrawal == nil) {
			return result, fmt.Errorf("%w: TON withdrawal settlement unavailable", ErrConflict)
		}
	}
	j := view(r).Jetton
	if bound {
		result, err = receipts.RecordNativeWithdrawal(ctx, request, chainreceipt.TONWithdrawalWallet{PublicKey: s.wallet.PublicKey, Subwallet: s.wallet.SubwalletID, Seqno: uint32(r.Seqno), ValidUntil: uint32(r.ValidUntil)})
		var failure *chainreceipt.TONWithdrawalFailure
		if errors.As(err, &failure) {
			if err = s.failWithdrawal(ctx, r, failure); err != nil {
				return result, err
			}
			return result, ErrTONWithdrawalFailed
		}
	} else if j.Master == "" {
		result, err = receipts.RecordSent(ctx, request)
	} else {
		result, err = receipts.RecordJettonSent(ctx, chainreceipt.TONJettonSentRequest{TONSentRequest: request, AssetID: r.AssetId, Master: j.Master, Wallet: j.Wallet, AttachTON: j.AttachTON, ForwardTON: j.ForwardTON, QueryID: j.QueryID})
	}
	if err != nil {
		return result, err
	}
	if err = s.store.broadcastResult(ctx, r.Id, true, ""); err != nil {
		return result, fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
	}
	if bound {
		cost, err := receipts.StoredNativeWithdrawalCost(ctx, request, result.Receipt.Transaction.Signature)
		if err != nil {
			return result, err
		}
		if err = s.settleWithdrawal(ctx, r, cost); err != nil {
			return result, err
		}
	}
	return result, nil
}

// NativeWithdrawalCost reads a reconciled transaction without contacting the node.
// The receive transaction hash is only a lookup hint. The signature, stored payload
// and both chain transactions must belong to this particular payment.
func (s *TON) NativeWithdrawalCost(ctx context.Context, key, recipientTx string, receipts *chainreceipt.TONService) (chainreceipt.TONNativeWithdrawalCost, error) {
	r, err := s.store.load(ctx, key)
	if err != nil {
		return chainreceipt.TONNativeWithdrawalCost{}, err
	}
	request, err := s.signedRequest(r)
	if err != nil {
		return chainreceipt.TONNativeWithdrawalCost{}, err
	}
	if r.RecoveryState == RecoveryFailed {
		return chainreceipt.TONNativeWithdrawalCost{}, ErrTONWithdrawalFailed
	}
	if view(r).Jetton.Master != "" {
		return chainreceipt.TONNativeWithdrawalCost{}, chainreceipt.ErrUnsupported
	}
	if recipientTx == "" {
		recipientTx = r.RecoveryReceiptHash
		if recipientTx == "" {
			return chainreceipt.TONNativeWithdrawalCost{}, chainreceipt.ErrUnconfirmed
		}
	}
	cost, err := receipts.StoredNativeWithdrawalCost(ctx, request, recipientTx)
	if err != nil {
		return chainreceipt.TONNativeWithdrawalCost{}, err
	}
	if r.RecoveryReceiptHash != "" && cost.RecipientTx != r.RecoveryReceiptHash {
		return chainreceipt.TONNativeWithdrawalCost{}, chainreceipt.ErrConflict
	}
	return cost, nil
}

func (s *TON) signedRequest(r *model.ChainSendIntent) (chainreceipt.TONSentRequest, error) {
	if r.State == Prepared {
		return chainreceipt.TONSentRequest{}, chainreceipt.ErrUnconfirmed
	}
	body, err := s.checkedPayload(r)
	if err != nil {
		return chainreceipt.TONSentRequest{}, err
	}
	if _, err = s.checkedArtifact(r, body); err != nil {
		return chainreceipt.TONSentRequest{}, err
	}
	return chainreceipt.TONSentRequest{Sender: r.Sender, Recipient: r.Recipient, Atoms: r.AmountAtoms, BodyHash: r.BodyHash}, nil
}
