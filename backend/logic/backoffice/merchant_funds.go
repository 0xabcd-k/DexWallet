package backoffice

import (
	"context"
	"errors"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Both holds are part of the payable. Every reservation competes for the
// same uncommitted amount, including later increases to a refund fee cap.
const (
	availablePayableSQL        = "balance_usd-refund_held_usd-settlement_held_usd"
	reserveRefundSQL           = "UPDATE merchant_payable SET refund_held_usd=refund_held_usd+? WHERE merchant_id=? AND " + availablePayableSQL + ">=?"
	devnetSettlementMinimumUSD = 10
)

func (s *Service) merchantRefundAvailable(ctx context.Context, merchant int64) (decimal.Decimal, error) {
	var v struct {
		Available decimal.Decimal `db:"available"`
	}
	err := s.store.conn.QueryRowCtx(ctx, &v, "SELECT "+availablePayableSQL+" AS available FROM merchant_payable WHERE merchant_id=?", merchant)
	return v.Available, err
}

type PayableTotals struct {
	Income         decimal.Decimal `db:"income"`
	Payable        decimal.Decimal `db:"payable"`
	RefundHeld     decimal.Decimal `db:"refund_held"`
	SettlementHeld decimal.Decimal `db:"settlement_held"`
	Available      decimal.Decimal `db:"available"`
}

type MerchantFunds struct {
	PayableTotals
	MerchantID         int64
	Minimum            decimal.Decimal
	Address            SettlementAddress
	CanQuote, CanApply bool
}

func (m *store) currentSettlementAddress(ctx context.Context, merchant int64, lock bool) (row SettlementAddress, err error) {
	q := addressSelect + " WHERE merchant_id=? AND state=? ORDER BY version DESC LIMIT 1"
	if lock {
		q += " FOR UPDATE"
	}
	err = m.conn.QueryRowCtx(ctx, &row, q, merchant, AddressApproved)
	if errors.Is(err, sqlx.ErrNotFound) {
		return SettlementAddress{}, nil
	}
	return row, err
}

func (s *Service) OwnMerchantFunds(ctx context.Context, a Actor) (v MerchantFunds, err error) {
	p, err := s.OwnOnboarding(ctx, a)
	if err != nil {
		return v, err
	}
	if p.MerchantID == 0 {
		return v, apperror.New(apperror.PermissionDenied, nil)
	}
	v.PayableTotals, err = s.store.payableTotals(ctx, p.MerchantID)
	if err != nil {
		return v, err
	}
	v.MerchantID = p.MerchantID
	v.Minimum = decimal.NewFromInt(devnetSettlementMinimumUSD)
	v.Address, err = s.store.currentSettlementAddress(ctx, p.MerchantID, false)
	if err != nil {
		return v, err
	}
	if chainassets.IsTONWithdrawalAsset(v.Address.AssetId) {
		v.CanQuote = p.State == Active && s.tonSettlementPreview.Treasury != "" && v.Address.Network == chainassets.TONTestnet
		if v.Address.AssetId == chainassets.TONDepositTestUSDT && s.tonSettlementPreview.JettonFeeBudgetNano <= 0 {
			v.CanQuote = false
		}
		v.CanApply = v.CanQuote && s.SettlementReviewEnabled(v.Address.AssetId)
		return v, nil
	}
	if chainassets.IsNileWithdrawalAsset(v.Address.AssetId) {
		v.CanQuote = p.State == Active && s.nileSettlementTreasury != "" && v.Address.Network == chainassets.TRONNile
		if v.Address.AssetId == chainassets.NileWithdrawalUSDT && s.nileSettlementUSDTEnergyLimitSun == 0 {
			v.CanQuote = false
		}
		v.CanApply = v.CanQuote && s.SettlementReviewEnabled(v.Address.AssetId)
		return v, nil
	}
	if chainassets.IsBaseWithdrawalAsset(v.Address.AssetId) {
		v.CanQuote = p.State == Active && s.baseSettlementTreasury != "" && v.Address.Network == chainassets.BaseSepolia
		v.CanApply = v.CanQuote && s.SettlementReviewEnabled(v.Address.AssetId)
		return v, nil
	}
	policy := SettlementPolicy(v.Address.AssetId)
	v.CanQuote = p.State == Active && s.settlementTreasury != "" && v.Address.Network == chainassets.SolanaDevnet &&
		policy != "" && (policy != TestUSDTSettlementGasPolicy || v.Address.AssetId == s.settlementTestUSDTAsset)
	v.CanApply = v.CanQuote && s.settlementApplications && (v.Address.AssetId == chainassets.SolanaDevnetSOL || s.SettlementReviewEnabled(v.Address.AssetId))
	return v, nil
}

func (m *store) payableTotals(ctx context.Context, merchantID int64) (v PayableTotals, err error) {
	// A new merchant may have no payable row. Compute all displayed balances
	// from one snapshot, including historical paid orders even after refunds.
	err = m.conn.QueryRowCtx(ctx, &v, `SELECT
 (SELECT COALESCE(SUM(amount_usd),0) FROM merchant_order WHERE merchant_id=? AND state=?) AS income,
 COALESCE(balance_usd,0) AS payable,COALESCE(refund_held_usd,0) AS refund_held,
 COALESCE(settlement_held_usd,0) AS settlement_held,COALESCE(`+availablePayableSQL+`,0) AS available
 FROM merchant_profile p LEFT JOIN merchant_payable f ON p.id=f.merchant_id WHERE p.id=?`, merchantID, OrderPaid, merchantID)
	return v, err
}
