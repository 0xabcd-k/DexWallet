package deposit

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	merchant "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type MerchantSOLRefundSource struct {
	BalanceUSD decimal.Decimal
	Snapshot   chainassets.DepositPreview
	Receipt    *model.SolDepositOrder
}

// Bind the stored quote, final receipt and credited merchant voucher to the
// same order before using any wallet or amounts from the original snapshot.
func ReadMerchantSolanaRefundSource(ctx context.Context, conn sqlx.SqlConn, order merchant.MerchantOrder, orderIdx, asset string) (MerchantSOLRefundSource, error) {
	var empty MerchantSOLRefundSource
	mismatch := apperror.New(apperror.Conflict, errors.New("SOL refund source differs from settled merchant payment"))
	_, token := chainassets.SolanaTokenMint(asset)
	if (asset != chainassets.SolanaDevnetSOL && !token) || order.State != merchant.OrderPaid || !order.SolQuoteIdx.Valid || !order.SolPayerId.Valid || (order.CombinedAttemptId.Valid && !chainassets.SupportsCombinedSolRefundAsset(asset)) || order.CombinedBaseId.Valid || order.CombinedTonId.Valid || order.BaseQuoteIdx.Valid || order.TonQuoteIdx.Valid {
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
		q.AssetID != o.AssetId || q.Beneficiary != nil ||
		q.SolMessage != o.MessageBase64 || q.MessageSHA256 != o.MessageSha256 || q.SolLastValidHeight != o.LastValidHeight ||
		q.ExpiresAt != quote.QuoteExpiresAt.UnixMilli() || o.AcceptedAt.Time.Before(quote.ConfirmedAt) || o.AcceptedAt.Time.UnixMilli() >= q.ExpiresAt {
		return empty, mismatch
	}
	balance := decimal.Zero
	if order.CombinedAttemptId.Valid {
		balance, err = combinedSolRefundBalance(ctx, conn, order, q)
		if err != nil {
			return empty, err
		}
	} else if q.CombinedBalanceUSD != "" || q.TargetUSD != order.AmountUsd.StringFixed(2) {
		return empty, mismatch
	}
	credited, err := merchantPaymentCredited(ctx, conn, order, o.CreditVoucherId.Int64)
	if err != nil {
		return empty, err
	}
	if !credited {
		return empty, mismatch
	}
	return MerchantSOLRefundSource{Snapshot: q, Receipt: o, BalanceUSD: balance}, nil
}

func merchantPaymentCredited(ctx context.Context, conn sqlx.SqlConn, order merchant.MerchantOrder, voucherID int64) (bool, error) {
	var credited bool
	err := conn.QueryRowCtx(ctx, &credited, `SELECT EXISTS(SELECT 1 FROM ledger_voucher v JOIN ledger_entry e ON e.voucher_id=v.id
 WHERE v.id=? AND v.business_type=? AND v.business_id=? AND v.action=? AND e.system_code=? AND e.side=? AND e.amount=?)`,
		voucherID, account.BusinessPayment, order.Id, account.ActionPost, account.SystemMerchantPayable, account.SideCredit, order.AmountUsd)
	return credited, err
}

// The merchant voucher covers the full purchase. Independently verify that the
// original payer actually spent the quoted USD share from the held account.
func combinedSolRefundBalance(ctx context.Context, conn sqlx.SqlConn, order merchant.MerchantOrder, q chainassets.DepositPreview) (decimal.Decimal, error) {
	var row struct {
		Balance  decimal.Decimal `db:"balance_usd"`
		Snapshot string          `db:"snapshot_json"`
	}
	err := conn.QueryRowCtx(ctx, &row, `SELECT c.balance_usd,c.snapshot_json FROM merchant_combined_sol_quote c
 JOIN account_hold h ON h.id=c.principal_hold_id AND h.business_type=? AND h.business_id=c.id AND h.status=? AND h.amount=c.balance_usd
 JOIN user_account a ON a.id=h.account_id AND a.user_id=c.payer_id AND a.kind=?
 JOIN ledger_voucher v ON v.id=h.resolved_voucher_id AND v.original_voucher_id=h.hold_voucher_id
   AND v.business_type=h.business_type AND v.business_id=c.id AND v.action=?
 JOIN ledger_entry e ON e.voucher_id=v.id AND e.account_id=a.id AND e.balance_part=? AND e.side=? AND e.amount=c.balance_usd
 WHERE c.id=? AND c.quote_idx=? AND c.order_id=? AND c.payer_id=? AND c.state=?`,
		account.BusinessCombinedSolPrincipal, am.HoldConsumed, am.KindUSD, account.ActionConsume, am.BalanceHeld, account.SideDebit,
		order.CombinedAttemptId.Int64, q.QuoteIdx, order.Id, order.SolPayerId.Int64, merchant.CombinedSolSettled)
	if err != nil && !errors.Is(err, sqlx.ErrNotFound) {
		return decimal.Zero, err
	}
	var reserved chainassets.DepositPreview
	if err != nil || !row.Balance.IsPositive() || row.Balance.GreaterThanOrEqual(order.AmountUsd) || row.Balance.StringFixed(2) != q.CombinedBalanceUSD ||
		order.AmountUsd.Sub(row.Balance).StringFixed(2) != q.TargetUSD || json.Unmarshal([]byte(row.Snapshot), &reserved) != nil ||
		reserved.MerchantOrderIdx != q.MerchantOrderIdx || reserved.QuoteIdx != q.QuoteIdx || reserved.SolMessage != q.SolMessage ||
		reserved.TargetUSD != q.TargetUSD || reserved.USDPerCoin != q.USDPerCoin || reserved.EstimatedGas != q.EstimatedGas {
		return decimal.Zero, apperror.New(apperror.Conflict, errors.New("combined SOL refund differs from consumed balance and signed payment"))
	}
	return row.Balance, nil
}
