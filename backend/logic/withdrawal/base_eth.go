package withdrawal

import (
	"fmt"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/shopspring/decimal"
)

// BaseETHDebitUSD prices an outcome using the original dollar rate and fee
// budget. The caller supplies verified actual wei at settlement, or the fee
// estimate when showing a preview. The USD account rounds down once.
func BaseETHDebitUSD(q chainassets.BaseETHWithdrawalQuote, feeWei decimal.Decimal, outcome string) (decimal.Decimal, error) {
	if feeWei.IsNegative() || !feeWei.IsInteger() {
		return decimal.Zero, fmt.Errorf("invalid Base network fee in wei")
	}
	switch outcome {
	case Completed:
		return baseChargeUSD(q, q.NetWei, feeWei), nil
	case OrdinaryFailure:
		return baseChargeUSD(q, decimal.Zero, feeWei), nil
	case PlatformFault:
		return decimal.Zero, nil
	default:
		return decimal.Zero, fmt.Errorf("unresolved Base withdrawal outcome %q", outcome)
	}
}
func baseChargeUSD(q chainassets.BaseETHWithdrawalQuote, delivered, actualFee decimal.Decimal) decimal.Decimal {
	atoms := delivered.Add(decimal.Min(actualFee, q.FeeBudgetWei))
	return decimal.Min(q.TotalUSD, atoms.Shift(-18).Mul(q.USDPerETH)).Truncate(2)
}

func BaseETHOrderDebit(r *model.UsdWithdrawal, feeWei decimal.Decimal) (decimal.Decimal, error) {
	return BaseETHDebitUSD(baseOrderTerms(r), feeWei, Completed)
}
