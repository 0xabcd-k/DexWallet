package deposit

import (
	"errors"
	"math/big"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

// Deposit IDs are local to each network. The action is part of the source key.
func CreditAction(asset string) account.Action {
	switch asset {
	case chainassets.SolanaDevnetSOL:
		return ActionCreditSol
	case chainassets.SolanaDevnetUSDC:
		return ActionCreditUSDC
	case baseusdc.AssetID:
		return baseCreditAction
	case chainassets.BaseSepoliaETH:
		return baseETHCreditAction
	case chainassets.TRONNileTRX:
		return tronCreditAction
	case chainassets.TONTestnetNative:
		return tonCreditAction
	case chainassets.TONDepositTestUSDT:
		return tonJettonCreditAction
	}
	if strings.HasPrefix(asset, chainassets.SolanaDevnetTestUSDTPrefix) {
		return ActionCreditTestUSDT
	}
	if strings.HasPrefix(asset, chainassets.TRONNile+":usdt:") {
		return tronUSDTCreditAction
	}
	return ""
}

// CreditActions bounds the reverse voucher scan to the chain's settlement
// operations. Historical deposit/post vouchers belong to a different source.
func CreditActions(network string) []account.Action {
	switch network {
	case chainassets.SolanaDevnet:
		return []account.Action{ActionCreditSol, ActionCreditUSDC, ActionCreditTestUSDT}
	case chainassets.BaseSepolia:
		return []account.Action{baseETHCreditAction, baseCreditAction}
	case chainassets.TRONNile:
		return []account.Action{tronCreditAction, tronUSDTCreditAction}
	case chainassets.TONTestnet:
		return []account.Action{tonCreditAction, tonJettonCreditAction}
	}
	return nil
}

// CreditCosts holds final execution facts, never the recorded USD amount.
type CreditCosts struct {
	FeeAtoms        string `db:"fee_atoms"`
	FundingLamports int64  `db:"funding"`
	StorageNano     int64  `db:"storage_nano"`
	SenderPaidNano  int64  `db:"sender_paid"`
	UserSignature   string `db:"user_signature"`
}

func (c CreditCosts) DepositNet(q chainassets.DepositPreview, atoms string) (decimal.Decimal, error) {
	invalid := errors.New("unverifiable deposit costs")
	fee, ok := new(big.Int).SetString(c.FeeAtoms, 10)
	if !ok || fee.Sign() < 0 || q.MerchantOrderIdx != "" || q.CombinedBalanceUSD != "" {
		return decimal.Zero, invalid
	}
	switch CreditAction(q.AssetID) {
	case ActionCreditSol, ActionCreditUSDC, ActionCreditTestUSDT:
		if !fee.IsInt64() {
			return decimal.Zero, invalid
		}
		return q.FinalizedSolUSD(fee.Int64(), c.FundingLamports, c.UserSignature)
	case baseETHCreditAction, baseCreditAction:
		cap, err := q.BaseFeeLimitWei()
		if err != nil || fee.Cmp(cap) > 0 {
			return decimal.Zero, invalid
		}
		return baseCreditAmount(q, atoms, fee, cap)
	case tronCreditAction, tronUSDTCreditAction:
		if fee.Sign() != 0 {
			return decimal.Zero, invalid
		}
		return nileDepositProceeds(q, atoms)
	case tonCreditAction, tonJettonCreditAction:
		if q.TON == nil || !fee.IsInt64() || fee.Sign() == 0 || c.StorageNano < 0 || c.SenderPaidNano < 0 || fee.Int64()-c.StorageNano < c.SenderPaidNano {
			return decimal.Zero, invalid
		}
		cost := decimal.New(fee.Int64()-c.StorageNano, -9)
		cap, err := decimal.NewFromString(q.MaxGas)
		if err != nil || cost.GreaterThan(cap) || (!q.TON.SeparatePlatformStorage && c.StorageNano != 0) ||
			q.TONDepositSenderFeeChanged(decimal.New(c.SenderPaidNano, -9)) {
			return decimal.Zero, invalid
		}
		return tonDepositProceeds(q, atoms, cost, c.SenderPaidNano)
	}
	return decimal.Zero, invalid
}
