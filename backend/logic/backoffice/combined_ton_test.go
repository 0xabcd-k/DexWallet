package backoffice

import (
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func TestTONUSDTBudgetsExcludeWalletSpendAndPlatformReserve(t *testing.T) {
	// The two fractional-cent budgets would cost one cent more if pooled.
	q := chainassets.MerchantTONUSDTPreview{
		USDPerTON: "625", GasBudgetTON: "0.003568113", WalletPaidTON: "0.000021185",
		PlatformReserveTON: "0.001", ChangeNetworkTON: "0.002901527", ChangeReserveTON: "0",
	}
	failure, change := tonUSDTFeeCaps(q)
	if failure.StringFixed(2) != "2.21" || change.StringFixed(2) != "1.81" {
		t.Fatal("incorrect separate fee caps", failure, change)
	}
	// An actual top-up to the payer's wallet shares the return budget. Round once.
	q.ChangeReserveTON = "0.000012"
	failure, change = tonUSDTFeeCaps(q)
	if failure.StringFixed(2) != "2.21" || change.StringFixed(2) != "1.82" {
		t.Fatal("incorrect wallet funding", failure, change)
	}
	q.WalletPaidTON, q.ChangeNetworkTON, q.ChangeReserveTON = q.GasBudgetTON, "0", "0"
	failure, change = tonUSDTFeeCaps(q)
	if !failure.IsZero() || !change.IsZero() {
		t.Fatal("no platform fees should be reserved", failure, change)
	}
}
