package httpapi

import (
	"context"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/shopspring/decimal"
)

func WithdrawalData(secret string, r *model.UsdWithdrawal) (types.WithdrawalData, error) {
	idx, err := EncodeIdx(secret, idcodec.Withdrawal, r.Id)
	status := r.Status
	if status == withdrawal.Quoted && !time.Now().Before(r.ExpiresAt) {
		status = withdrawal.Expired
	}
	decimals := int32(9)
	if r.AssetId != chainassets.SolanaDevnetSOL && r.AssetId != chainassets.TONTestnetNative {
		decimals = 6
	}
	gasDecimals := int32(9)
	if r.AssetId == chainassets.BaseSepoliaETH {
		decimals = 18
	}
	if chainassets.IsBaseWithdrawalAsset(r.AssetId) {
		gasDecimals = 18
	}
	if chainassets.IsNileWithdrawalAsset(r.AssetId) {
		gasDecimals = 6
	}
	gasRate := withdrawal.GasRate(r)
	d := types.WithdrawalData{GasUsdPerCoin: gasRate.String(), FailureFeeRule: r.FailureFeeRule, Idx: idx, AssetId: r.AssetId, Recipient: r.Recipient, TotalUsd: r.TotalUsd.StringFixed(2), NetQuantity: r.NetAtoms.Shift(-decimals).String(), FeeQuantity: r.FeeAtoms.Shift(-gasDecimals).String(), FeeUsd: r.FeeAtoms.Shift(-gasDecimals).Mul(gasRate).String(), UsdPerCoin: r.UsdPerCoin.String(), RateSource: r.RateSource, ExpiresAt: r.ExpiresAt.UnixMilli(), Status: status, TxSignature: r.TxSignature, ReviewReason: r.ReviewReason}
	if r.AssetId == chainassets.TONDepositTestUSDT {
		funding := decimal.New(r.TonJettonFundingNano.Int64, -9)
		d.TonReceiptHash = r.TonReceiptHash
		if r.TonActualFundingNano.Valid {
			actual := r.TonActualFundingNano.Decimal.Shift(-9)
			d.ActualStorageTon = actual.String()
			d.ActualStorageUsd = actual.Mul(gasRate).String()
		}
		d.StorageFundingRule, d.JettonReceipt, d.TonRecipientState = r.TonStorageRule, r.TonJettonReceipt, r.TonRecipientState
		d.EstimatedStorageTon, d.EstimatedStorageUsd = funding.String(), funding.Mul(gasRate).String()
	}
	if r.AssetId == chainassets.TONTestnetNative {
		fee := decimal.NewFromInt(r.TonRecipientFeeNano.Int64)
		d.TonRecipientState = r.TonRecipientState
		d.TonReceiptHash = r.TonReceiptHash
		if r.TonActualRecipientFeeNano.Valid {
			actualFee := r.TonActualRecipientFeeNano.Decimal
			d.ActualRecipientFeeTon = actualFee.Shift(-9).String()
			d.ActualGainTon = r.NetAtoms.Sub(actualFee).Shift(-9).String()
		}
		d.EstimatedRecipientFeeTon = fee.Shift(-9).String()
		d.EstimatedGainTon = r.NetAtoms.Sub(fee).Shift(-9).String()
	}
	if r.FirstReceiptFeeAtoms.IsPositive() {
		d.FirstReceiptFeeUsd = r.FirstReceiptFeeAtoms.Shift(-gasDecimals).Mul(gasRate).String()
	}
	if r.ActualAtaFunding.Valid {
		d.ActualAtaFundingUsd = decimal.Min(r.FirstReceiptFeeAtoms, decimal.NewFromInt(r.ActualAtaFunding.Int64)).Shift(-9).Mul(gasRate).String()
		debit := withdrawal.SolTokenFundedDebit(r, r.ActualAtaFunding.Int64)
		d.ChargedUsd = debit.StringFixed(2)
		d.ReturnedUsd = r.TotalUsd.Sub(debit).StringFixed(2)
		actualFunding := decimal.NewFromInt(r.ActualAtaFunding.Int64)
		principal := r.NetAtoms.Shift(-decimals).Mul(r.UsdPerCoin)
		network := r.FeeAtoms.Shift(-gasDecimals).Mul(gasRate)
		funding := decimal.Min(actualFunding, r.FirstReceiptFeeAtoms).Shift(-gasDecimals).Mul(gasRate)
		d.OrderRoundingUsd = decimal.Min(r.TotalUsd, principal.Add(network).Add(funding)).Sub(debit).String()
		d.OutsideAccountFundingSol = decimal.Max(decimal.Zero, actualFunding.Sub(r.FirstReceiptFeeAtoms)).Shift(-gasDecimals).String()
	}
	if r.EstimatedEnergySun.Valid {
		energy := decimal.NewFromInt(r.EstimatedEnergySun.Int64)
		d.EstimatedEnergyTrx = energy.Shift(-6).String()
		d.EstimatedBandwidthTrx = r.EstimatedFeeAtoms.Decimal.Sub(energy).Shift(-6).String()
	}
	if r.EstimatedFeeAtoms.Valid {
		d.EstimatedFeeQuantity = r.EstimatedFeeAtoms.Decimal.Shift(-gasDecimals).String()
		estimated := r.EstimatedFeeAtoms.Decimal
		if r.TonJettonFundingNano.Valid {
			estimated = estimated.Add(decimal.NewFromInt(r.TonJettonFundingNano.Int64))
		}
		debit, e := withdrawal.OrderDebit(r, estimated)
		if e != nil {
			return types.WithdrawalData{}, e
		}
		d.EstimatedDebitUsd = debit.StringFixed(2)
	}
	if r.ActualFeeAtoms.Valid {
		d.ActualFeeQuantity = r.ActualFeeAtoms.Decimal.Shift(-gasDecimals).String()
		actual := r.ActualFeeAtoms.Decimal
		if r.TonActualFundingNano.Valid {
			actual = actual.Add(r.TonActualFundingNano.Decimal)
		}
		debit, err := withdrawal.OrderDebit(r, actual)
		if err != nil {
			return types.WithdrawalData{}, err
		}
		d.ChargedUsd = debit.StringFixed(2)
		d.ReturnedUsd = r.TotalUsd.Sub(debit).StringFixed(2)
		principal := r.NetAtoms.Shift(-decimals).Mul(r.UsdPerCoin)
		authorizedCost := decimal.Min(actual, r.FeeAtoms).Shift(-gasDecimals).Mul(gasRate)
		d.OrderRoundingUsd = decimal.Min(r.TotalUsd, principal.Add(authorizedCost)).Sub(debit).String()
		d.OutsideFeeBudgetQuantity = decimal.Max(decimal.Zero, actual.Sub(r.FeeAtoms)).Shift(-gasDecimals).String()
	}
	if r.FailureFeeAtoms.Valid {
		actualAtoms := r.FailureFeeAtoms.Decimal
		if r.TonFailureStorageNano.Valid {
			actualAtoms = actualAtoms.Add(r.TonFailureStorageNano.Decimal)
		}
		actual := actualAtoms.Shift(-gasDecimals)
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
			// Legacy aggregate is the unrecovered outlay. Only a recorded platform
			// fault establishes waste. Storage and authorized precision are separate.
			spent := actual.Mul(gasRate)
			execution := r.FailureFeeAtoms.Decimal.Shift(-gasDecimals).Mul(gasRate)
			d.FailurePlatformCostUsd = spent.Sub(charged).String()
			d.FailurePlatformStorageUsd = spent.Sub(execution).String()
			d.FailurePlatformWasteUsd, d.FailureOutsideAuthorizationUsd, d.FailureRoundingUsd = "0", "0", "0"
			if r.FailureDecision == withdrawal.PlatformFault {
				d.FailurePlatformWasteUsd = execution.String()
			} else {
				authorized := withdrawal.FailureAuthorizedUSD(r)
				d.FailureOutsideAuthorizationUsd = execution.Sub(authorized).String()
				d.FailureRoundingUsd = authorized.Sub(authorized.Truncate(2)).String()
			}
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
