package chainsend

import (
	"context"
	"fmt"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const merchantRefundPrefix = "merchant-sol-refund:"

type MerchantPayoutSettlement interface {
	ValidatePayout(context.Context, *model.SolanaPayout) error
	SettlePayout(context.Context, *model.SolanaPayout, chainreceipt.Receipt) error
	FailPayout(context.Context, *model.SolanaPayout, *chainreceipt.SolanaPayoutFailure) error
}

func (s *Solana) WithMerchantRefund(service MerchantPayoutSettlement) *Solana {
	s.merchantRefund = service
	return s
}
func (r *SolanaRecovery) WithMerchantRefund(service MerchantPayoutSettlement) *SolanaRecovery {
	r.executor.WithMerchantRefund(service)
	return r
}

func (s *Solana) InsertMerchantRefund(ctx context.Context, tx sqlx.Session, refundID, previousID int64, asset, recipient, atoms string, plan chainassets.SolReturnTransfer, signature string) (int64, error) {
	if err := transaction.RequireSession(ctx, tx); err != nil {
		return 0, err
	}
	_, token := chainassets.SolanaTokenMint(asset)
	if refundID <= 0 || previousID < 0 || plan.Block.LastValidBlockHeight <= 0 || s.merchantRefund == nil || (asset != solanaNativeAsset && !token) {
		return 0, ErrSolanaIntent
	}
	key := fmt.Sprintf("%s%d:%d", merchantRefundPrefix, refundID, previousID)
	return s.insertSignedTransfer(ctx, tx, key, asset, recipient, atoms, plan.Block, signature, plan.CreateATA)
}

const merchantSettlementPrefix = "merchant-sol-settlement:"

func (s *Solana) WithMerchantSettlement(service MerchantPayoutSettlement) *Solana {
	s.merchantSettlement = service
	return s
}
func (r *SolanaRecovery) WithMerchantSettlement(service MerchantPayoutSettlement) *SolanaRecovery {
	r.executor.WithMerchantSettlement(service)
	return r
}

// The accepted quote is unique to this settlement. A new signature requires
// either a different quote or a proven terminal predecessor.
func (s *Solana) InsertMerchantSettlement(ctx context.Context, tx sqlx.Session, quoteID, previousID int64, asset, recipient, atoms string, plan chainassets.SolReturnTransfer, signature string) (int64, error) {
	if err := transaction.RequireSession(ctx, tx); err != nil {
		return 0, err
	}
	_, token := chainassets.SolanaTokenMint(asset)
	if quoteID <= 0 || previousID < 0 || plan.Block.LastValidBlockHeight <= 0 || plan.BlockhashSlot <= 0 || s.merchantSettlement == nil || (asset != solanaNativeAsset && !token) || (plan.CreateATA && !token) || (plan.Funding != 0 && !plan.CreateATA) {
		return 0, ErrSolanaIntent
	}
	key := fmt.Sprintf("%s%d:%d", merchantSettlementPrefix, quoteID, previousID)
	return s.insertSignedTransfer(ctx, tx, key, asset, recipient, atoms, plan.Block, signature, plan.CreateATA)
}

const surplusPrefix = "sol-surplus:"

func (s *Solana) WithSurplusReturn(service MerchantPayoutSettlement) *Solana {
	s.surplusReturn = service
	return s
}
func (r *SolanaRecovery) WithSurplusReturn(service MerchantPayoutSettlement) *SolanaRecovery {
	r.executor.WithSurplusReturn(service)
	return r
}

// Unique per event and terminal predecessor. The business transaction owns
// the matching payer consent and no observer may broadcast without it.
func (s *Solana) InsertSurplusReturn(ctx context.Context, tx sqlx.Session, event, previous int64, asset, recipient, atoms string, plan chainassets.SolReturnTransfer, signature string) (int64, error) {
	if err := transaction.RequireSession(ctx, tx); err != nil {
		return 0, err
	}
	_, token := chainassets.SolanaTokenMint(asset)
	if event <= 0 || previous < 0 || plan.Block.LastValidBlockHeight <= 0 || s.surplusReturn == nil ||
		(asset != solanaNativeAsset && !token) ||
		(plan.CreateATA && !token) || (plan.Funding != 0 && !plan.CreateATA) {
		return 0, ErrSolanaIntent
	}
	return s.insertSignedTransfer(ctx, tx, fmt.Sprintf("%s%d:%d", surplusPrefix, event, previous), asset, recipient, atoms, plan.Block, signature, plan.CreateATA)
}

func (s *Solana) WithTreasuryMove(service MerchantPayoutSettlement) *Solana {
	s.treasuryMove = service
	return s
}
func (r *SolanaRecovery) WithTreasuryMove(service MerchantPayoutSettlement) *SolanaRecovery {
	r.executor.WithTreasuryMove(service)
	return r
}

func TreasuryMoveKey(id int64) string {
	return fmt.Sprintf("%s%d", chainreceipt.TreasuryMovePrefix, id)
}

// One approved transfer owns one message. An unresolved signature may only
// be followed under this key, never replaced by a second signed payout.
func (s *Solana) InsertTreasuryMove(ctx context.Context, tx sqlx.Session, id int64, asset, recipient, atoms string, plan chainassets.SolReturnTransfer, signature string) (int64, error) {
	if err := transaction.RequireSession(ctx, tx); err != nil {
		return 0, err
	}
	if s.treasuryMove == nil || id <= 0 || plan.Block.LastValidBlockHeight <= 0 || plan.BlockhashSlot <= 0 {
		return 0, ErrSolanaIntent
	}
	return s.insertSignedTransfer(ctx, tx, TreasuryMoveKey(id), asset, recipient, atoms, plan.Block, signature, plan.CreateATA)
}
