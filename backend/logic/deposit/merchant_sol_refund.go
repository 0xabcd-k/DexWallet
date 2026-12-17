package deposit

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	merchant "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type MerchantSOLRefundSource struct {
	Snapshot chainassets.DepositPreview
	Receipt  *model.SolDepositOrder
}

// Bind the stored quote, final receipt and credited merchant voucher to the
// same order before using any wallet or amounts from the original snapshot.
func ReadMerchantSolanaRefundSource(ctx context.Context, conn sqlx.SqlConn, order merchant.MerchantOrder, orderIdx, asset string) (MerchantSOLRefundSource, error) {
	var empty MerchantSOLRefundSource
	mismatch := apperror.New(apperror.Conflict, errors.New("SOL refund source differs from settled merchant payment"))
	_, token := chainassets.SolanaTokenMint(asset)
	if (asset != chainassets.SolanaDevnetSOL && !token) || order.State != merchant.OrderPaid || !order.SolQuoteIdx.Valid || !order.SolPayerId.Valid || order.CombinedAttemptId.Valid || order.CombinedBaseId.Valid || order.CombinedTonId.Valid || order.BaseQuoteIdx.Valid || order.TonQuoteIdx.Valid {
		return empty, mismatch
	}
	idx := order.SolQuoteIdx.String
	o, err := model.NewSolDepositOrderModel(conn).FindOneByQuoteIdx(ctx, idx)
	if err != nil {
		return empty, err
	}
	if o.AssetId != asset || o.ExecutionState != SolFinalized || !o.AcceptedAt.Valid ||
		!o.CreditedAt.Valid || !o.CreditVoucherId.Valid || !o.CreditedUsd.Valid || !o.CreditedUsd.Decimal.Equal(order.AmountUsd) ||
		o.FinalizedSlot <= 0 || !o.TxSignature.Valid || o.SponsorPolicy != devnetSponsorPolicy || o.ActualFundingLamports < 0 || (asset == chainassets.SolanaDevnetSOL && o.ActualFundingLamports != 0) {
		return empty, mismatch
	}
	quote, err := model.NewDepositQuoteConfirmationModel(conn).FindOne(ctx, idx)
	if err != nil {
		return empty, err
	}
	var q chainassets.DepositPreview
	if err = json.Unmarshal([]byte(quote.SnapshotJson), &q); err != nil {
		return empty, err
	}
	if quote.UserId != order.SolPayerId.Int64 || q.MerchantOrderIdx != orderIdx || q.QuoteIdx != idx || q.SolOrderIdx != o.OrderIdx ||
		q.AssetID != o.AssetId || q.CombinedBalanceUSD != "" || q.TargetUSD != order.AmountUsd.StringFixed(2) ||
		q.SolMessage != o.MessageBase64 || q.MessageSHA256 != o.MessageSha256 || q.SolLastValidHeight != o.LastValidHeight ||
		q.ExpiresAt != quote.QuoteExpiresAt.UnixMilli() || o.AcceptedAt.Time.Before(quote.ConfirmedAt) || o.AcceptedAt.Time.UnixMilli() >= q.ExpiresAt {
		return empty, mismatch
	}
	credited, err := merchantPaymentCredited(ctx, conn, order, o.CreditVoucherId.Int64)
	if err != nil {
		return empty, err
	}
	if !credited {
		return empty, mismatch
	}
	return MerchantSOLRefundSource{Snapshot: q, Receipt: o}, nil
}

func merchantPaymentCredited(ctx context.Context, conn sqlx.SqlConn, order merchant.MerchantOrder, voucherID int64) (bool, error) {
	var credited bool
	err := conn.QueryRowCtx(ctx, &credited, `SELECT EXISTS(SELECT 1 FROM ledger_voucher v JOIN ledger_entry e ON e.voucher_id=v.id
 WHERE v.id=? AND v.business_type=? AND v.business_id=? AND v.action=? AND e.system_code=? AND e.side=? AND e.amount=?)`,
		voucherID, account.BusinessPayment, order.Id, account.ActionPost, account.SystemMerchantPayable, account.SideCredit, order.AmountUsd)
	return credited, err
}
