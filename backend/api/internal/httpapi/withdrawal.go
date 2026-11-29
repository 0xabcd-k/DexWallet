package httpapi

import (
	"context"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/shopspring/decimal"
)

// The isolated App build uses Capacitor's HTTPS origin. This browser boundary is not device attestation.
func WithdrawalAppActor(ctx context.Context) (Authorization, error) {
	a, err := Authorized(ctx)
	if err == nil && a.Origin != "https://localhost" {
		err = apperror.New(apperror.PermissionDenied, nil)
	}
	return a, err
}
func WithdrawalData(secret string, r *model.UsdWithdrawal) (types.WithdrawalData, error) {
	idx, err := EncodeIdx(secret, idcodec.Withdrawal, r.Id)
	status := r.Status
	if status == withdrawal.Quoted && !time.Now().Before(r.ExpiresAt) {
		status = withdrawal.Expired
	}
	decimals := int32(9)
	if r.AssetId == chainassets.SolanaDevnetUSDC {
		decimals = 6
	}
	gasRate := withdrawal.GasRate(r)
	d := types.WithdrawalData{GasUsdPerCoin: gasRate.String(), FailureFeeRule: r.FailureFeeRule, Idx: idx, AssetId: r.AssetId, Recipient: r.Recipient, TotalUsd: r.TotalUsd.StringFixed(2), NetQuantity: r.NetAtoms.Shift(-decimals).String(), FeeQuantity: r.FeeAtoms.Shift(-9).String(), FeeUsd: r.FeeAtoms.Shift(-9).Mul(gasRate).String(), UsdPerCoin: r.UsdPerCoin.String(), RateSource: r.RateSource, ExpiresAt: r.ExpiresAt.UnixMilli(), Status: status, TxSignature: r.TxSignature, ReviewReason: r.ReviewReason}
	if r.FailureFeeAtoms.Valid {
		actual := r.FailureFeeAtoms.Decimal.Shift(-9)
		held, charged := decimal.Zero, decimal.Zero
		if status == withdrawal.FailureReview {
			held = withdrawal.FailureBillableUSD(r)
		}
		if r.FailureDecision == withdrawal.OrdinaryFailure {
			charged = withdrawal.FailureBillableUSD(r)
		}
		d.FailureActualFeeQuantity, d.FailureActualFeeUsd = actual.String(), actual.Mul(gasRate).String()
		d.FailureHeldUsd, d.FailureUserFeeUsd, d.FailureReturnedUsd = held.StringFixed(2), charged.StringFixed(2), r.TotalUsd.Sub(held).Sub(charged).StringFixed(2)
		d.FailureDecision, d.FailureSlot = r.FailureDecision, r.FailureSlot.Int64
		if status == withdrawal.Failed {
			d.FailurePlatformCostUsd = actual.Mul(gasRate).Sub(charged).String()
		}
		if r.FailureReason != "" {
			d.ReviewReason = r.FailureReason
		}
	}
	return d, err
}
func WithdrawalReply(ctx context.Context, secret string, r *model.UsdWithdrawal, err error) (*types.WithdrawalResponse, error) {
	if err != nil {
		return nil, err
	}
	d, err := WithdrawalData(secret, r)
	if err != nil {
		return nil, err
	}
	return &types.WithdrawalResponse{Code: SuccessCode, Message: "OK", TraceId: TraceID(ctx), Data: d}, nil
}
func WithdrawalCursor(secret, idx string) (int64, error) {
	if idx == "" {
		return 0, nil
	}
	return DecodeIdx(secret, idcodec.Withdrawal, idx)
}
func WithdrawalNext(secret string, next int64) (string, error) {
	if next == 0 {
		return "", nil
	}
	return EncodeIdx(secret, idcodec.Withdrawal, next)
}
