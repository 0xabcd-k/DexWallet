package backoffice

import (
	"context"
	"errors"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (s *Service) MerchantBaseRefundAsset(ctx context.Context, chain *chainassets.Service, order model.MerchantOrder) (string, error) {
	if !s.RefundsEnabled() || !deposit.IsSingleBasePayment(order) {
		return "", nil
	}
	var asset string
	err := s.store.conn.QueryRowCtx(ctx, &asset, `SELECT d.asset_id FROM base_deposit_order d JOIN merchant_base_payment p USING(quote_idx)
 WHERE d.quote_idx=? AND p.order_id=? AND d.state=? AND d.credit_voucher_id IS NOT NULL AND p.settled_at IS NOT NULL`, order.BaseQuoteIdx.String, order.Id, deposit.BaseCredited)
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

type MerchantBaseUSDCRefundPreview struct {
	OrderNo, PaymentIdx, WalletHint, Contract                                string
	PaidUSDC, OriginalFeeUSDC, ChangeUSDC, PrincipalUSDC                     string
	OriginalUSDPerUSDC, RefundUSDPerUSDC, RefundUSDPerETH, PrincipalValueUSD string
	Fee                                                                      chainassets.BaseChangeGasQuote
	ExpiresAt                                                                int64
}

// A preview never authorizes a transfer or reserves merchant funds.
func (s *Service) PreviewMerchantBaseUSDCRefund(ctx context.Context, chain *chainassets.Service, no string) (MerchantBaseUSDCRefundPreview, error) {
	plan, err := s.estimateMerchantBaseRefund(ctx, chain, no, baseusdc.AssetID)
	if err != nil {
		return MerchantBaseUSDCRefundPreview{}, err
	}
	source, quote := plan.source, plan.quote
	return MerchantBaseUSDCRefundPreview{
		OrderNo: plan.order.OrderNo, PaymentIdx: plan.paymentIdx, WalletHint: plan.walletHint, Contract: baseusdc.SepoliaContract,
		PaidUSDC: source.Snapshot.PayQuantity, OriginalFeeUSDC: source.Charged.String(), ChangeUSDC: source.Change.String(), PrincipalUSDC: source.Principal.String(),
		OriginalUSDPerUSDC: source.Snapshot.USDPerCoin, RefundUSDPerUSDC: quote.AssetRate.String(), RefundUSDPerETH: quote.ETHRate.String(),
		PrincipalValueUSD: source.Principal.Mul(quote.AssetRate).String(), Fee: quote.Fee, ExpiresAt: quote.Expires.UnixMilli(),
	}, nil
}
