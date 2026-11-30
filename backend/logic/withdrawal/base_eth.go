package withdrawal

import (
	"fmt"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/shopspring/decimal"
)

// BaseETHDebitUSD prices an outcome using the original dollar rate and fee
// budget. The caller supplies verified actual wei at settlement, or the fee
// estimate when showing a preview. The USD account rounds down once.
func BaseETHDebitUSD(q chainassets.BaseETHWithdrawalQuote, feeWei decimal.Decimal, outcome string) (decimal.Decimal, error) {
	return baseDebitUSD(q.TotalUSD, q.NetWei.Shift(-18).Mul(q.USDPerETH), q.USDPerETH, q.FeeBudgetWei, feeWei, outcome)
}

// BaseUSDCDebitUSD values the delivered USDC and the authorized ETH fee at the
// two rates in the original quote. Round only after adding the dollar values.
func BaseUSDCDebitUSD(q chainassets.BaseUSDCWithdrawalQuote, feeWei decimal.Decimal, outcome string) (decimal.Decimal, error) {
	return baseDebitUSD(q.TotalUSD, q.NetAtoms.Shift(-6).Mul(q.USDPerUSDC), q.USDPerETH, q.FeeBudgetWei, feeWei, outcome)
}

func baseDebitUSD(total, principalUSD, usdPerETH, budgetWei, feeWei decimal.Decimal, outcome string) (decimal.Decimal, error) {
	if feeWei.IsNegative() || !feeWei.IsInteger() {
		return decimal.Zero, fmt.Errorf("invalid Base network fee in wei")
	}
	feeUSD := baseFeeUSD(feeWei, budgetWei, usdPerETH)
	switch outcome {
	case Completed:
		return decimal.Min(total, principalUSD.Add(feeUSD)).Truncate(2), nil
	case OrdinaryFailure:
		return decimal.Min(total, feeUSD).Truncate(2), nil
	case PlatformFault:
		return decimal.Zero, nil
	default:
		return decimal.Zero, fmt.Errorf("unresolved Base withdrawal outcome %q", outcome)
	}
}

func OrderDebit(r *model.UsdWithdrawal, feeAtoms decimal.Decimal) (decimal.Decimal, error) {
	if chainassets.IsNileWithdrawalAsset(r.AssetId) || r.AssetId == chainassets.TONTestnetNative || r.AssetId == chainassets.TONDepositTestUSDT {
		places := int32(-6)
		if r.AssetId == chainassets.TONTestnetNative {
			places = -9
		}
		if feeAtoms.IsNegative() || !feeAtoms.IsInteger() {
			return decimal.Zero, fmt.Errorf("invalid network fee in atomic units for %s", r.AssetId)
		}
		principal := r.NetAtoms.Shift(places).Mul(r.UsdPerCoin)
		gasPlaces := places
		if r.AssetId == chainassets.TONDepositTestUSDT {
			gasPlaces = -9
		}
		fee := decimal.Min(feeAtoms, r.FeeAtoms).Shift(gasPlaces).Mul(GasRate(r))
		return decimal.Min(r.TotalUsd, principal.Add(fee)).Truncate(2), nil
	}
	if r.AssetId == baseusdc.AssetID {
		return BaseUSDCDebitUSD(baseUSDCOrderTerms(r), feeAtoms, Completed)
	}
	return BaseETHDebitUSD(baseOrderTerms(r), feeAtoms, Completed)
}

func baseFeeUSD(actual, budget, usdPerETH decimal.Decimal) decimal.Decimal {
	return decimal.Min(actual, budget).Shift(-18).Mul(usdPerETH)
}
