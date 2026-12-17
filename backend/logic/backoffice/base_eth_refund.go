package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
)

func (s *Service) BaseETHRefundPreviewAvailable(ctx context.Context, chain *chainassets.Service, order model.MerchantOrder) (bool, error) {
	if !s.RefundsEnabled() || !deposit.IsSingleBasePayment(order) || !chain.SupportsMerchantBase(chainassets.BaseSepoliaETH) {
		return false, nil
	}
	var eligible bool
	err := s.store.conn.QueryRowCtx(ctx, &eligible, `SELECT EXISTS(SELECT 1 FROM base_deposit_order d JOIN merchant_base_payment p USING(quote_idx)
 WHERE d.quote_idx=? AND p.order_id=? AND d.asset_id=? AND d.state=? AND d.credit_voucher_id IS NOT NULL AND p.settled_at IS NOT NULL)`, order.BaseQuoteIdx.String, order.Id, chainassets.BaseSepoliaETH, deposit.BaseCredited)
	return eligible, err
}

type MerchantBaseETHRefundPreview struct {
	OrderNo, PaymentIdx, WalletHint                       string
	PaidETH, OriginalFeeETH, ChangeETH, PrincipalETH      string
	OriginalUSDPerETH, RefundUSDPerETH, PrincipalValueUSD string
	Fee                                                   chainassets.BaseChangeGasQuote
	ExpiresAt                                             int64
}

func (s *Service) PreviewMerchantBaseETHRefund(ctx context.Context, chain *chainassets.Service, no string) (MerchantBaseETHRefundPreview, error) {
	var empty MerchantBaseETHRefundPreview
	if !s.RefundsEnabled() || !chain.SupportsMerchantBase(chainassets.BaseSepoliaETH) {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	order, err := s.refundOrder(ctx, no)
	if err != nil {
		return empty, err
	}
	orderIdx, err := s.Idx(OrderRealm, order.Id)
	if err != nil {
		return empty, err
	}
	paymentIdx, err := s.Idx(PaymentRealm, order.Id)
	if err != nil {
		return empty, err
	}
	source, err := deposit.ReadMerchantBaseETHRefundSource(ctx, s.store.conn, order, orderIdx)
	if err != nil {
		return empty, err
	}
	q := source.Snapshot
	quote, err := chain.EstimateMerchantBaseETHRefund(ctx, order.MerchantId, q, source.Principal)
	if err != nil {
		return empty, err
	}
	wallet := q.WalletAddress
	return MerchantBaseETHRefundPreview{
		OrderNo: order.OrderNo, PaymentIdx: paymentIdx, WalletHint: wallet[:6] + "…" + wallet[len(wallet)-4:],
		PaidETH: q.PayQuantity, OriginalFeeETH: source.Charged.String(), ChangeETH: source.Change.String(), PrincipalETH: source.Principal.String(),
		OriginalUSDPerETH: q.USDPerCoin, RefundUSDPerETH: quote.Rate.String(), PrincipalValueUSD: source.Principal.Mul(quote.Rate).String(),
		Fee: quote.Fee, ExpiresAt: quote.Expires.UnixMilli(),
	}, nil
}
