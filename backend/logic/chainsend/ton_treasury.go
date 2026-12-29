package chainsend

import (
	"context"
	"crypto/ed25519"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type TONTreasurySettlement interface {
	ValidateTONMove(context.Context, *model.ChainSendIntent, chainassets.TONMoveEstimator) error
	SettleTONMove(context.Context, *model.ChainSendIntent, chainreceipt.TONNativeWithdrawalCost) error
	SettleTONUSDTMove(context.Context, *model.ChainSendIntent, chainreceipt.TONJettonWithdrawalCost) error
	FailTONMove(context.Context, *model.ChainSendIntent, *chainreceipt.TONWithdrawalFailure) error
}

func isTONMove(key string) bool { return strings.HasPrefix(key, chainreceipt.TreasuryMovePrefix) }

func (s *TON) WithTreasuryMove(m TONTreasurySettlement) { s.treasury = m }

func (s *TON) InsertTreasuryMove(ctx context.Context, tx sqlx.Session, id int64, plan chainassets.TONMovePlan, key ed25519.PrivateKey) (int64, string, error) {
	if s.treasury == nil || id <= 0 {
		return 0, "", ErrConflict
	}
	if plan.Jetton.Sender != "" {
		return s.insertJetton(ctx, tx, TreasuryMoveKey(id), plan.Jetton, key)
	}
	return s.insertNativeTransfer(ctx, tx, TreasuryMoveKey(id), plan.Native, key)
}

// A stale or unavailable simulator must never block observation of an
// already signed transfer. Recheck sequence and costs only for submission.
func (s *TON) checkMove(ctx context.Context, r *model.ChainSendIntent, broadcast bool) error {
	if r.RecoveryState == RecoveryFailed {
		return ErrTONWithdrawalFailed
	}
	if s.treasury == nil || r.State == Prepared || !chainassets.IsTONWithdrawalAsset(r.AssetId) {
		return ErrConflict
	}
	var node chainassets.TONMoveEstimator
	if broadcast && r.State != Submitted {
		if r.Attempts != 0 || r.State == BroadcastUnknown {
			return ErrOutcomeUnknown
		}
		var ok bool
		node, ok = s.broadcaster.(chainassets.TONMoveEstimator)
		if !ok {
			return ErrConflict
		}
	}
	return s.treasury.ValidateTONMove(ctx, r, node)
}
