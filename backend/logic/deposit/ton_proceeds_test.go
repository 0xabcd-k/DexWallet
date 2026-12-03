package deposit

import (
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

func TestJettonProceedsDoNotChargeExistingSenderFundsTwice(t *testing.T) {
	// Use the observed amounts with prices placing the deduction across a cent.
	q := chainassets.DepositPreview{AssetID: chainassets.TONDepositTestUSDT, PayDecimals: 6, USDPerCoin: "2", GasUSDPerCoin: "7", NetUSD: "0.01"}
	fee := decimal.New(3643213, -9)
	got, err := tonDepositProceeds(q, "17640", fee, 75086)
	if err != nil || got.StringFixed(2) != "0.01" {
		t.Fatal("sender-paid rent reduced the credit", got, err)
	}
	if _, err = tonDepositProceeds(q, "17640", fee, 0); err == nil {
		t.Fatal("insufficient net proceeds accepted")
	}
}

func TestGrossJettonProceeds(t *testing.T) {
	q := chainassets.DepositPreview{AssetID: chainassets.TONDepositTestUSDT, Beneficiary: &chainassets.DepositBeneficiary{UserID: 2},
		GrossUSD: "10.00", PayDecimals: 6, USDPerCoin: "1", GasUSDPerCoin: "2", EstimatedSenderPaidGas: "0.2", NetUSD: "9.00"}
	// The user wallet paid $0.40 directly. Of $9.60 received, only the
	// platform's remaining $0.60 is deducted.
	credit, err := tonDepositProceeds(q, "9600000", decimal.RequireFromString("0.5"), 200000000)
	if err != nil || credit.StringFixed(2) != "9.00" {
		t.Fatal(credit, err)
	}
}
