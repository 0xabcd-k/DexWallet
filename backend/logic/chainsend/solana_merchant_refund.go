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

type MerchantRefundSettlement interface {
	ValidatePayout(context.Context, *model.SolanaPayout) error
	SettlePayout(context.Context, *model.SolanaPayout, chainreceipt.Receipt) error
	FailPayout(context.Context, *model.SolanaPayout, *chainreceipt.SolanaPayoutFailure) error
}

func (s *Solana) WithMerchantRefund(service MerchantRefundSettlement) *Solana {
	s.merchantRefund = service
	return s
}
func (r *SolanaRecovery) WithMerchantRefund(service MerchantRefundSettlement) *SolanaRecovery {
	r.executor.WithMerchantRefund(service)
	return r
}

func (s *Solana) InsertMerchantRefund(ctx context.Context, tx sqlx.Session, refundID, previousID int64, recipient, atoms string, block chainassets.SolanaBlock, signature string) (int64, error) {
	if err := transaction.RequireSession(ctx, tx); err != nil {
		return 0, err
	}
	if refundID <= 0 || previousID < 0 || block.LastValidBlockHeight <= 0 || s.merchantRefund == nil {
		return 0, ErrSolanaIntent
	}
	key := fmt.Sprintf("%s%d:%d", merchantRefundPrefix, refundID, previousID)
	return s.insertSignedTransfer(ctx, tx, key, solanaNativeAsset, recipient, atoms, block, signature, false)
}
