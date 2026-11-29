package withdrawal

import (
	"fmt"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

// BaseETHDebitUSD prices an outcome using the original dollar rate and fee
// budget. The caller supplies verified actual wei at settlement, or the fee
// estimate when showing a preview. The USD account rounds down once.
func BaseETHDebitUSD(q chainassets.BaseETHWithdrawalQuote, feeWei decimal.Decimal, outcome string) (decimal.Decimal, error) {
	if feeWei.IsNegative() || !feeWei.IsInteger() {
		return decimal.Zero, fmt.Errorf("invalid Base network fee in wei")
	}
	atoms := decimal.Min(feeWei, q.FeeBudgetWei)
	switch outcome {
	case Completed:
		atoms = atoms.Add(q.NetWei)
	case OrdinaryFailure:
	case PlatformFault:
		return decimal.Zero, nil
	default:
		return decimal.Zero, fmt.Errorf("unresolved Base withdrawal outcome %q", outcome)
	}
	return decimal.Min(q.TotalUSD, atoms.Shift(-18).Mul(q.USDPerETH)).Truncate(2), nil
}
