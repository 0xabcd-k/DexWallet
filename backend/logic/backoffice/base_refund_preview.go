package backoffice

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (s *Service) MerchantBaseRefundAsset(ctx context.Context, chain *chainassets.Service, order model.MerchantOrder) (string, error) {
	if !s.RefundsEnabled() || !deposit.IsBaseRefundOrder(order) {
		return "", nil
	}
	var asset string
	err := s.store.conn.QueryRowCtx(ctx, &asset, `SELECT d.asset_id FROM base_deposit_order d JOIN merchant_base_payment p USING(quote_idx)
 LEFT JOIN merchant_combined_base_quote c ON c.quote_idx=p.quote_idx
 WHERE d.quote_idx=? AND p.order_id=? AND d.state=? AND d.credit_voucher_id IS NOT NULL AND p.settled_at IS NOT NULL
 AND c.id <=> ? AND (c.id IS NULL OR (c.state=? AND c.order_id=p.order_id AND c.payer_id=p.payer_id))`,
		order.BaseQuoteIdx.String, order.Id, deposit.BaseCredited, order.CombinedBaseId, model.CombinedBaseSettled)
	if errors.Is(err, sqlx.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !chain.SupportsMerchantBase(asset) {
		return "", nil
	}
	return asset, nil
}

type baseRefundEstimate struct {
	order                  model.MerchantOrder
	previousID             int64
	paymentIdx, walletHint string
	source                 deposit.MerchantBaseRefundSource
	quote                  chainassets.BaseRefundEstimate
}

func (s *Service) estimateMerchantBaseRefund(ctx context.Context, chain *chainassets.Service, no, asset string) (baseRefundEstimate, error) {
	var empty baseRefundEstimate
	if !s.RefundsEnabled() || !chain.SupportsMerchantBase(asset) {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	order, err := s.refundOrder(ctx, no)
	if err != nil {
		return empty, err
	}
	last, err := s.LatestBaseRefund(ctx, order.Id)
	if err != nil {
		return empty, err
	}
	if last.Id != 0 && last.State != RefundRejected {
		return empty, apperror.New(apperror.Conflict, nil)
	}
	orderIdx, err := s.Idx(OrderRealm, order.Id)
	if err != nil {
		return empty, err
	}
	paymentIdx, err := s.Idx(PaymentRealm, order.Id)
	if err != nil {
		return empty, err
	}
	source, err := deposit.ReadMerchantBaseRefundSource(ctx, s.store.conn, order, orderIdx, asset)
	if err != nil {
		return empty, err
	}
	q := source.Snapshot
	quote, err := chain.EstimateMerchantBaseRefund(ctx, order.MerchantId, q)
	if err != nil {
		return empty, err
	}
	wallet := q.WalletAddress
	return baseRefundEstimate{order: order, previousID: last.Id, paymentIdx: paymentIdx, walletHint: wallet[:6] + "…" + wallet[len(wallet)-4:], source: source, quote: quote}, nil
}

type MerchantRefundFunding struct {
	QuoteIdx, PrincipalUSD, FeeBudgetUSD, AvailableUSD, EstimatedDebitUSD, ShortfallUSD string
}

func (s *Service) baseRefundEnabled(asset string, combined bool) bool {
	if combined {
		return asset == chainassets.BaseSepoliaETH && s.combinedBaseETHRefunds ||
			asset == baseusdc.AssetID && s.combinedBaseUSDCRefunds
	}
	return asset == chainassets.BaseSepoliaETH || asset == baseusdc.AssetID && s.baseUSDCRefunds
}

// The token amount stays fixed. Only the merchant's USD reservation uses
// the two rates from this quote, truncated separately for principal and Gas.
func (s *Service) quoteBaseRefund(ctx context.Context, plan baseRefundEstimate) (MerchantRefundFunding, error) {
	var v, empty MerchantRefundFunding
	order, source, quote := plan.order, plan.source, plan.quote
	q := source.Snapshot
	var usdcRate string
	if q.AssetID == baseusdc.AssetID {
		usdcRate = quote.AssetRate.String()
	}
	available, err := s.merchantRefundAvailable(ctx, order.MerchantId)
	if err != nil {
		return empty, err
	}
	principal := source.Principal.Mul(quote.AssetRate).Truncate(2)
	capWei := decimal.RequireFromString(quote.Fee.BudgetETH).Shift(18)
	capUSD := baseFeeUSD(capWei, quote.ETHRate)
	total := source.BalanceUSD.Add(principal).Add(capUSD)
	v.PrincipalUSD, v.FeeBudgetUSD = principal.StringFixed(2), capUSD.StringFixed(2)
	v.AvailableUSD, v.EstimatedDebitUSD = available.StringFixed(2), total.StringFixed(2)
	v.ShortfallUSD = decimal.Max(decimal.Zero, total.Sub(available)).StringFixed(2)
	if total.GreaterThan(available) || !principal.IsPositive() || !s.baseRefundEnabled(q.AssetID, order.CombinedBaseId.Valid) {
		return v, nil
	}
	result, err := s.store.conn.ExecCtx(ctx, `INSERT INTO merchant_base_refund
 (order_id,combined_base_id,balance_usd,previous_id,state,payment_hash,sender,recipient,asset_id,principal_atoms,usd_per_usdc,usd_per_eth,principal_usd,original_cap_wei,fee_cap_wei,fee_cap_usd,expires_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, order.Id, order.CombinedBaseId, source.BalanceUSD, plan.previousID, BaseRefundQuoted, source.PaymentHash, strings.ToLower(q.FeePayer), strings.ToLower(q.WalletAddress), q.AssetID, source.PrincipalAtoms, usdcRate, quote.ETHRate.String(), principal, capWei, capWei, capUSD, quote.Expires.UTC().Truncate(time.Millisecond))
	if err != nil {
		return empty, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return empty, err
	}
	v.QuoteIdx, err = s.Idx(BaseRefundRealm, id)
	return v, err
}

type MerchantBaseETHRefundPreview struct {
	ExecutionEnabled bool
	BalanceUSD       string
	MerchantRefundFunding
	OrderNo, PaymentIdx, WalletHint                       string
	PaidETH, OriginalFeeETH, ChangeETH, PrincipalETH      string
	OriginalUSDPerETH, RefundUSDPerETH, PrincipalValueUSD string
	Fee                                                   chainassets.BaseChangeGasQuote
	ExpiresAt                                             int64
}

func (s *Service) PreviewMerchantBaseETHRefund(ctx context.Context, chain *chainassets.Service, no string) (MerchantBaseETHRefundPreview, error) {
	var empty MerchantBaseETHRefundPreview
	plan, err := s.estimateMerchantBaseRefund(ctx, chain, no, chainassets.BaseSepoliaETH)
	if err != nil {
		return empty, err
	}
	order, source, quote := plan.order, plan.source, plan.quote
	q := source.Snapshot
	v := MerchantBaseETHRefundPreview{
		ExecutionEnabled: s.baseRefundEnabled(q.AssetID, order.CombinedBaseId.Valid),
		OrderNo:          order.OrderNo, PaymentIdx: plan.paymentIdx, WalletHint: plan.walletHint,
		PaidETH: q.PayQuantity, OriginalFeeETH: source.Charged.String(), ChangeETH: source.Change.String(), PrincipalETH: source.Principal.String(),
		OriginalUSDPerETH: q.USDPerCoin, RefundUSDPerETH: quote.ETHRate.String(), PrincipalValueUSD: source.Principal.Mul(quote.ETHRate).String(),
		Fee: quote.Fee, ExpiresAt: quote.Expires.UnixMilli(),
	}
	if order.CombinedBaseId.Valid {
		v.BalanceUSD = source.BalanceUSD.StringFixed(2)
	}
	v.MerchantRefundFunding, err = s.quoteBaseRefund(ctx, plan)
	return v, err
}

type MerchantBaseUSDCRefundPreview struct {
	BalanceUSD       string
	ExecutionEnabled bool
	MerchantRefundFunding
	OrderNo, PaymentIdx, WalletHint, Contract                                string
	PaidUSDC, OriginalFeeUSDC, ChangeUSDC, PrincipalUSDC                     string
	OriginalUSDPerUSDC, RefundUSDPerUSDC, RefundUSDPerETH, PrincipalValueUSD string
	Fee                                                                      chainassets.BaseChangeGasQuote
	ExpiresAt                                                                int64
}

func (s *Service) PreviewMerchantBaseUSDCRefund(ctx context.Context, chain *chainassets.Service, no string) (MerchantBaseUSDCRefundPreview, error) {
	plan, err := s.estimateMerchantBaseRefund(ctx, chain, no, baseusdc.AssetID)
	if err != nil {
		return MerchantBaseUSDCRefundPreview{}, err
	}
	source, quote := plan.source, plan.quote
	v := MerchantBaseUSDCRefundPreview{
		ExecutionEnabled: s.baseRefundEnabled(source.Snapshot.AssetID, plan.order.CombinedBaseId.Valid),
		OrderNo:          plan.order.OrderNo, PaymentIdx: plan.paymentIdx, WalletHint: plan.walletHint, Contract: baseusdc.SepoliaContract,
		PaidUSDC: source.Snapshot.PayQuantity, OriginalFeeUSDC: source.Charged.String(), ChangeUSDC: source.Change.String(), PrincipalUSDC: source.Principal.String(),
		OriginalUSDPerUSDC: source.Snapshot.USDPerCoin, RefundUSDPerUSDC: quote.AssetRate.String(), RefundUSDPerETH: quote.ETHRate.String(),
		PrincipalValueUSD: source.Principal.Mul(quote.AssetRate).String(), Fee: quote.Fee, ExpiresAt: quote.Expires.UnixMilli(),
	}
	if plan.order.CombinedBaseId.Valid {
		v.BalanceUSD = source.BalanceUSD.StringFixed(2)
	}
	v.MerchantRefundFunding, err = s.quoteBaseRefund(ctx, plan)
	return v, err
}
