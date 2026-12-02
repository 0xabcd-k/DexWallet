package httpapi

import (
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/shopspring/decimal"
)

func TestFailedTONWithdrawalIncludesStorageOnlyInPlatformCost(t *testing.T) {
	r := model.UsdWithdrawal{Id: 1, AssetId: chainassets.TONTestnetNative, Status: withdrawal.Failed, TotalUsd: decimal.New(255, -2),
		UsdPerCoin: decimal.NewFromInt(50), FeeAtoms: decimal.NewFromInt(1000000), FailureFeeRule: withdrawal.TONNativeFeeRule, FailureDecision: withdrawal.OrdinaryFailure,
		FailureFeeAtoms: decimal.NewNullDecimal(decimal.NewFromInt(321602)), TonFailureStorageNano: decimal.NewNullDecimal(decimal.NewFromInt(51)), TonReceiptHash: strings.Repeat("a", 64)}
	d, err := WithdrawalData(strings.Repeat("t", 32), &r)
	if err != nil || d.FailureActualFeeQuantity != "0.000321653" || d.FailureActualFeeUsd != "0.01608265" || d.FailureReturnedUsd != "2.54" || d.FailureUserFeeUsd != "0.01" || d.FailurePlatformCostUsd != "0.00608265" || d.FailurePlatformStorageUsd != "0.00000255" || d.FailureRoundingUsd != "0.0060801" || d.FailureOutsideAuthorizationUsd != "0" || d.TonReceiptHash != r.TonReceiptHash {
		t.Fatal(d, err)
	}
	// Put historical storage across the next cent boundary. It can never raise the user's fee.
	r.TonFailureStorageNano = decimal.NewNullDecimal(decimal.NewFromInt(100000))
	d, err = WithdrawalData(strings.Repeat("t", 32), &r)
	if err != nil || d.FailureUserFeeUsd != "0.01" || d.FailureActualFeeUsd != "0.0210801" || d.FailurePlatformCostUsd != "0.0110801" {
		t.Fatal(d, err)
	}
}

func TestJettonFailureUsesOriginalGasRateAndCap(t *testing.T) {
	r := model.UsdWithdrawal{Id: 1, AssetId: chainassets.TONDepositTestUSDT, Status: withdrawal.Failed, TotalUsd: decimal.New(7, -2),
		UsdPerCoin: decimal.NewFromInt(1), GasUsdPerCoin: decimal.NewNullDecimal(decimal.NewFromInt(100)), FeeAtoms: decimal.NewFromInt(250000),
		FailureFeeRule: withdrawal.TONUSDTFailureRule, FailureDecision: withdrawal.OrdinaryFailure, FailureFeeAtoms: decimal.NewNullDecimal(decimal.NewFromInt(374201)),
		TonFailureStorageNano: decimal.NewNullDecimal(decimal.NewFromInt(14)), TonReceiptHash: strings.Repeat("b", 64)}
	d, err := WithdrawalData(strings.Repeat("t", 32), &r)
	if err != nil || d.FailureUserFeeUsd != "0.02" || d.FailureReturnedUsd != "0.05" || d.FailurePlatformCostUsd != "0.0174215" || d.FailureActualFeeQuantity != "0.000374215" || d.FailurePlatformStorageUsd != "0.0000014" || d.FailureRoundingUsd != "0.005" || d.FailureOutsideAuthorizationUsd != "0.0124201" || d.FailurePlatformWasteUsd != "0" {
		t.Fatal(d, err)
	}
}

func TestBaseWithdrawalSuccessfulReceiptSeparatesBudgetAndOrderRounding(t *testing.T) {
	r := model.UsdWithdrawal{Id: 1, AssetId: chainassets.BaseSepoliaETH, Status: withdrawal.Completed, TotalUsd: decimal.NewFromInt(1),
		NetAtoms: decimal.NewFromInt(450000000000000), UsdPerCoin: decimal.NewFromInt(2000),
		FeeAtoms: decimal.NewFromInt(7500000000000), ActualFeeAtoms: decimal.NewNullDecimal(decimal.NewFromInt(9000000000000))}
	d, err := WithdrawalData(strings.Repeat("t", 32), &r)
	if err != nil || d.ChargedUsd != "0.91" || d.ReturnedUsd != "0.09" || d.OrderRoundingUsd != "0.005" || d.OutsideFeeBudgetQuantity != "0.0000015" {
		t.Fatal(d, err)
	}
}
