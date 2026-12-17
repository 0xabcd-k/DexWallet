package deposit

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	merchant "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type MerchantBaseRefundSource struct {
	PaymentHash                                string
	VoucherID, PayerID                         int64
	Snapshot                                   chainassets.DepositPreview
	Principal, PrincipalAtoms, Charged, Change decimal.Decimal
}

func IsSingleBasePayment(order merchant.MerchantOrder) bool {
	return order.State == merchant.OrderPaid && order.BaseQuoteIdx.Valid && !order.SolQuoteIdx.Valid && !order.TonQuoteIdx.Valid &&
		!order.CombinedAttemptId.Valid && !order.CombinedBaseId.Valid && !order.CombinedTonId.Valid
}

// BaseCredited records the verified final receipt. Recover the signed total and
// the two separately settled amounts without depending on change payout status.
func ReadMerchantBaseRefundSource(ctx context.Context, conn sqlx.SqlConn, order merchant.MerchantOrder, orderIdx, asset string) (MerchantBaseRefundSource, error) {
	var empty MerchantBaseRefundSource
	mismatch := apperror.New(apperror.Conflict, errors.New("Base refund differs from credited merchant order"))
	if !IsSingleBasePayment(order) || !chainassets.IsBaseWithdrawalAsset(asset) {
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
		q.QuoteIdx != idx || q.MerchantOrderIdx != orderIdx || q.AssetID != o.AssetId || q.CombinedBalanceUSD != "" ||
		q.TargetUSD != order.AmountUsd.StringFixed(2) || !strings.EqualFold(q.FeePayer, o.Sponsor) ||
		q.ExpiresAt != quote.QuoteExpiresAt.UnixMilli() || o.AcceptedAt.Before(quote.ConfirmedAt) || o.AcceptedAt.UnixMilli() >= q.ExpiresAt {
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
	return MerchantBaseRefundSource{PaymentHash: o.TxHash.String, VoucherID: o.CreditVoucherId.Int64, PayerID: payment.PayerId, Snapshot: q, Principal: terms.Principal, PrincipalAtoms: terms.Principal.Shift(terms.Decimals), Charged: charged, Change: change}, nil
}
