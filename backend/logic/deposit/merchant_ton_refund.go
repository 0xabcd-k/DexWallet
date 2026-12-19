package deposit

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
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

type MerchantTONRefundSource struct {
	BalanceUSD                     decimal.Decimal
	PaymentHash, Sender, Recipient string
	PayerID, VoucherID             int64
	Snapshot                       chainassets.DepositPreview
	Principal, Charged, Change     decimal.Decimal
	WalletPaidTON                  decimal.Decimal
}

func IsTONPayment(order merchant.MerchantOrder) bool {
	return order.State == merchant.OrderPaid && order.TonQuoteIdx.Valid && !order.SolQuoteIdx.Valid && !order.BaseQuoteIdx.Valid &&
		!order.CombinedAttemptId.Valid && !order.CombinedBaseId.Valid
}

// TonCredited records the verified receive trace. Bind the two W5 signatures and
// the signed order to that receipt and its merchant-payable posting.
func ReadMerchantTONRefundSource(ctx context.Context, conn sqlx.SqlConn, order merchant.MerchantOrder, orderIdx, asset string) (MerchantTONRefundSource, error) {
	var empty MerchantTONRefundSource
	mismatch := apperror.New(apperror.Conflict, errors.New("TON refund differs from credited merchant payment"))
	if !IsTONPayment(order) || (asset != chainassets.TONTestnetNative && asset != chainassets.TONDepositTestUSDT) {
		return empty, mismatch
	}
	idx := order.TonQuoteIdx.String
	o, err := model.NewTonDepositOrderModel(conn).FindOneByQuoteIdx(ctx, idx)
	if err != nil {
		return empty, err
	}
	receipt, err := hex.DecodeString(o.ReceiveHash.String)
	if o.State != TonCredited || o.ExecutionFailed != 0 || !o.ReceiveHash.Valid || err != nil || len(receipt) != 32 ||
		!o.PlatformSignature.Valid || !o.DispatchHash.Valid || !o.ActualFeeNano.Valid || !o.PlatformStorageNano.Valid ||
		!o.CreditVoucherId.Valid || !o.CreditedUsd.Valid || !o.CreditedUsd.Decimal.Equal(order.AmountUsd) {
		return empty, mismatch
	}
	g, err := merchant.NewMerchantTonFeeQuoteModel(conn).FindOneByQuoteIdx(ctx, idx)
	if err != nil {
		return empty, err
	}
	record, err := model.NewDepositQuoteConfirmationModel(conn).FindOne(ctx, idx)
	if err != nil {
		return empty, err
	}
	var q chainassets.DepositPreview
	if err = json.Unmarshal([]byte(record.SnapshotJson), &q); err != nil {
		return empty, err
	}
	if g.OrderId != order.Id || g.PayerId != record.UserId || !g.AcceptedAt.Valid || !g.AcceptedAt.Time.Equal(o.AcceptedAt) ||
		g.FailureHoldId != o.FailureFeeHoldId || g.ReturnEventId.Valid ||
		q.AssetID != asset || q.QuoteIdx != idx || q.MerchantOrderIdx != orderIdx || q.TargetUSD != order.AmountUsd.Sub(g.CombinedBalanceUsd).StringFixed(2) ||
		record.QuoteExpiresAt.UnixMilli() != q.ExpiresAt || o.AcceptedAt.Before(record.ConfirmedAt) || o.AcceptedAt.UnixMilli() >= q.ExpiresAt {
		return empty, mismatch
	}
	if order.CombinedTonId.Valid {
		if asset != chainassets.TONTestnetNative || order.CombinedTonId.Int64 != g.Id || !g.PrincipalHoldId.Valid ||
			!g.CombinedBalanceUsd.IsPositive() || q.CombinedBalanceUSD != g.CombinedBalanceUsd.StringFixed(2) {
			return empty, mismatch
		}
		// Only the consumed principal is refundable. Change and failure fees have independent holds.
		var consumed bool
		err = conn.QueryRowCtx(ctx, &consumed, `SELECT EXISTS(SELECT 1 FROM account_hold h
 JOIN user_account a ON a.id=h.account_id AND a.user_id=? AND a.kind=?
 JOIN ledger_voucher v ON v.id=h.resolved_voucher_id AND v.original_voucher_id=h.hold_voucher_id
   AND v.business_type=h.business_type AND v.business_id=h.business_id AND v.action=?
 JOIN ledger_entry e ON e.voucher_id=v.id AND e.account_id=a.id AND e.balance_part=? AND e.side=? AND e.amount=h.amount
 WHERE h.id=? AND h.business_type=? AND h.business_id=? AND h.status=? AND h.amount=?)`,
			g.PayerId, am.KindUSD, account.ActionConsume, am.BalanceHeld, account.SideDebit,
			g.PrincipalHoldId.Int64, account.BusinessCombinedTONPrincipal, g.Id, am.HoldConsumed, g.CombinedBalanceUsd)
		if err != nil {
			return empty, err
		}
		if !consumed {
			return empty, mismatch
		}
	} else if !g.CombinedBalanceUsd.IsZero() || g.PrincipalHoldId.Valid || q.CombinedBalanceUSD != "" {
		return empty, mismatch
	}
	var principal decimal.Decimal
	if asset == chainassets.TONDepositTestUSDT {
		principal, err = q.MerchantTONUSDTPrincipal()
	} else {
		principal, err = q.MerchantTONPrincipal()
	}
	if err != nil {
		return empty, apperror.New(apperror.Conflict, err)
	}
	if _, err = acceptedTONReserve(o, q); err != nil {
		return empty, apperror.New(apperror.Conflict, err)
	}
	relay, err := q.BindTONDeposit(o.UserSignature, o.OrderSignature)
	if err != nil || relay.AuthHash != o.AuthHash {
		return empty, mismatch
	}
	user, _ := hex.DecodeString(o.UserSignature)
	platform, err := hex.DecodeString(o.PlatformSignature.String)
	if err != nil || len(platform) != ed25519.SignatureSize {
		return empty, mismatch
	}
	signed, err := q.TONRelay(user, platform)
	if err != nil || signed.DispatchHash != o.DispatchHash.String {
		return empty, mismatch
	}
	var charged, change, walletPaid decimal.Decimal
	if asset == chainassets.TONDepositTestUSDT {
		if signed.Jetton == nil || !o.JettonPaymentKey.Valid || o.JettonPaymentKey.String != chainassets.TONJettonPaymentKey(signed.Sender, signed.Jetton.PaymentHash) ||
			!o.JettonSenderFeeNano.Valid || !g.ChangeDueUsdt.Valid || g.ChangeDueNano.Valid {
			return empty, mismatch
		}
		usd, due, e := q.MerchantJettonSettlement(signed.Atoms.String(), o.ActualFeeNano.Int64, o.PlatformStorageNano.Int64, o.JettonSenderFeeNano.Int64)
		if e != nil || !due.Equal(g.ChangeDueUsdt.Decimal) || usd.String() != order.PaidFeeUsd {
			return empty, mismatch
		}
		change = due
		charged = decimal.RequireFromString(q.PayQuantity).Sub(principal).Sub(change)
		walletPaid = decimal.New(o.JettonSenderFeeNano.Int64, -9)
	} else {
		fee, due, usd, e := merchantTONCosts(q, o.ActualFeeNano.Int64, o.PlatformStorageNano.Int64)
		if e != nil || o.JettonPaymentKey.Valid || !g.ChangeDueNano.Valid || g.ChangeDueUsdt.Valid || due != g.ChangeDueNano.Int64 || usd.String() != order.PaidFeeUsd {
			return empty, mismatch
		}
		charged, change = fee, decimal.New(due, -9)
	}
	credited, err := merchantPaymentCredited(ctx, conn, order, o.CreditVoucherId.Int64)
	if err != nil {
		return empty, err
	}
	if !credited {
		return empty, mismatch
	}
	return MerchantTONRefundSource{BalanceUSD: g.CombinedBalanceUsd, PaymentHash: o.ReceiveHash.String, Sender: signed.Recipient, Recipient: signed.Sender, PayerID: g.PayerId, VoucherID: o.CreditVoucherId.Int64, Snapshot: q, Principal: principal, Charged: charged, Change: change, WalletPaidTON: walletPaid}, nil
}
