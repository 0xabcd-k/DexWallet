package deposit

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	merchant "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type MerchantBaseRefundSource struct {
	PaymentHash                                string
	BalanceUSD                                 decimal.Decimal
	VoucherID, PayerID                         int64
	Snapshot                                   chainassets.DepositPreview
	Principal, PrincipalAtoms, Charged, Change decimal.Decimal
}

func IsBaseRefundOrder(order merchant.MerchantOrder) bool {
	return order.State == merchant.OrderPaid && order.BaseQuoteIdx.Valid && !order.SolQuoteIdx.Valid && !order.TonQuoteIdx.Valid &&
		!order.CombinedAttemptId.Valid && !order.CombinedTonId.Valid
}

// BaseCredited records the verified final receipt. Recover the signed total and
// the two separately settled amounts without depending on change payout status.
func ReadMerchantBaseRefundSource(ctx context.Context, conn sqlx.SqlConn, order merchant.MerchantOrder, orderIdx, asset string) (MerchantBaseRefundSource, error) {
	var empty MerchantBaseRefundSource
	mismatch := apperror.New(apperror.Conflict, errors.New("Base refund differs from credited merchant order"))
	if !IsBaseRefundOrder(order) || !chainassets.IsBaseWithdrawalAsset(asset) {
		return empty, mismatch
	}
	idx := order.BaseQuoteIdx.String
	o, err := model.NewBaseDepositOrderModel(conn).FindOneByQuoteIdx(ctx, idx)
	if err != nil {
		return empty, err
	}
	if o.State != BaseCredited || o.AssetId != asset || !o.TxHash.Valid || !o.SponsorNonce.Valid || o.FinalizedHeight <= 0 ||
		!o.CreditVoucherId.Valid || !o.CreditedUsd.Valid || !o.CreditedUsd.Decimal.Equal(order.AmountUsd) {
		return empty, mismatch
	}
	payment, err := merchant.NewMerchantBasePaymentModel(conn).FindOne(ctx, idx)
	if err != nil {
		return empty, err
	}
	quote, err := model.NewDepositQuoteConfirmationModel(conn).FindOne(ctx, idx)
	if err != nil {
		return empty, err
	}
	var q chainassets.DepositPreview
	if err = json.Unmarshal([]byte(quote.SnapshotJson), &q); err != nil {
		return empty, err
	}
	if !payment.SettledAt.Valid || payment.OrderId != order.Id || payment.PayerId != quote.UserId ||
		q.QuoteIdx != idx || q.MerchantOrderIdx != orderIdx || q.AssetID != o.AssetId || !strings.EqualFold(q.FeePayer, o.Sponsor) ||
		q.ExpiresAt != quote.QuoteExpiresAt.UnixMilli() || o.AcceptedAt.Before(quote.ConfirmedAt) || o.AcceptedAt.UnixMilli() >= q.ExpiresAt {
		return empty, mismatch
	}
	balance := decimal.Zero
	if order.CombinedBaseId.Valid {
		if asset != chainassets.BaseSepoliaETH {
			return empty, mismatch
		}
		balance, err = combinedBaseRefundBalance(ctx, conn, order, quote)
		if err != nil {
			return empty, err
		}
		if !balance.IsPositive() || balance.StringFixed(2) != q.CombinedBalanceUSD {
			return empty, mismatch
		}
	} else if q.CombinedBalanceUSD != "" {
		return empty, mismatch
	}
	if order.AmountUsd.Sub(balance).StringFixed(2) != q.TargetUSD {
		return empty, mismatch
	}
	proof, err := q.BaseAuthorization()
	if err != nil {
		return empty, apperror.New(apperror.Conflict, err)
	}
	data, err := proof.Data(o.UserSignature)
	if err != nil {
		return empty, apperror.New(apperror.Conflict, err)
	}
	wire, err := hexutil.Decode(o.SignedWire)
	var tx types.Transaction
	if err != nil || tx.UnmarshalBinary(wire) != nil || tx.Hash().Hex() != o.TxHash.String || tx.Nonce() != uint64(o.SponsorNonce.Int64) {
		return empty, mismatch
	}
	if err = chainassets.CheckBaseDepositWire(q, &tx, data); err != nil {
		return empty, apperror.New(apperror.Conflict, err)
	}
	terms, err := q.MerchantBasePayment()
	if err != nil {
		return empty, err
	}
	wei, ok := new(big.Int).SetString(o.ActualFeeWei, 10)
	if !ok || wei.Sign() < 0 || wei.BitLen() > 256 {
		return empty, mismatch
	}
	charged, change, usd := terms.Settle(wei)
	if charged.Shift(terms.Decimals).String() != payment.ChargedAtoms || change.Shift(terms.Decimals).String() != payment.RefundAtoms || usd.String() != order.PaidFeeUsd {
		return empty, mismatch
	}
	credited, err := merchantPaymentCredited(ctx, conn, order, o.CreditVoucherId.Int64)
	if err != nil {
		return empty, err
	}
	if !credited {
		return empty, mismatch
	}
	return MerchantBaseRefundSource{BalanceUSD: balance, PaymentHash: o.TxHash.String, VoucherID: o.CreditVoucherId.Int64, PayerID: payment.PayerId, Snapshot: q, Principal: terms.Principal, PrincipalAtoms: terms.Principal.Shift(terms.Decimals), Charged: charged, Change: change}, nil
}

// Only the consumed principal hold belongs to the payer. The two gas grants
// and the original change transfer settle independently of this refund.
func combinedBaseRefundBalance(ctx context.Context, conn sqlx.SqlConn, order merchant.MerchantOrder, quote *model.DepositQuoteConfirmation) (decimal.Decimal, error) {
	var row struct {
		Balance decimal.Decimal `db:"balance_usd"`
	}
	err := conn.QueryRowCtx(ctx, &row, `SELECT c.balance_usd FROM merchant_combined_base_quote c
 JOIN account_hold h ON h.id=c.principal_hold_id AND h.business_type=? AND h.business_id=c.id AND h.status=? AND h.amount=c.balance_usd
 JOIN user_account a ON a.id=h.account_id AND a.user_id=c.payer_id AND a.kind=?
 JOIN ledger_voucher v ON v.id=h.resolved_voucher_id AND v.original_voucher_id=h.hold_voucher_id
   AND v.business_type=h.business_type AND v.business_id=c.id AND v.action=?
 JOIN ledger_entry e ON e.voucher_id=v.id AND e.account_id=a.id AND e.balance_part=? AND e.side=? AND e.amount=c.balance_usd
 WHERE c.id=? AND c.quote_idx=? AND c.order_id=? AND c.payer_id=? AND c.state=? AND c.snapshot_json=?`,
		account.BusinessCombinedBasePrincipal, am.HoldConsumed, am.KindUSD, account.ActionConsume, am.BalanceHeld, account.SideDebit,
		order.CombinedBaseId.Int64, quote.QuoteIdx, order.Id, quote.UserId, merchant.CombinedBaseSettled, quote.SnapshotJson)
	if errors.Is(err, sqlx.ErrNotFound) {
		return decimal.Zero, apperror.New(apperror.Conflict, errors.New("combined Base refund missing matching consumed USD principal"))
	}
	return row.Balance, err
}
