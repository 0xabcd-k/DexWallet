package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
)

func (s *Service) MerchantTONRefundAvailable(ctx context.Context, chain *chainassets.Service, order model.MerchantOrder) (bool, error) {
	if !s.RefundsEnabled() || !chain.SupportsMerchantTONPreview() || !deposit.IsSingleTONPayment(order) {
		return false, nil
	}
	var available bool
	err := s.store.conn.QueryRowCtx(ctx, &available, `SELECT EXISTS(SELECT 1 FROM merchant_ton_fee_quote g JOIN ton_deposit_order d USING(quote_idx)
 WHERE g.order_id=? AND g.quote_idx=? AND g.accepted_at IS NOT NULL AND g.change_due_nano IS NOT NULL AND g.change_due_usdt IS NULL
 AND g.principal_hold_id IS NULL AND g.return_event_id IS NULL AND d.state=? AND d.credit_voucher_id IS NOT NULL)`, order.Id, order.TonQuoteIdx.String, deposit.TonCredited)
	return available, err
}

type MerchantTONRefundPreview struct {
	OrderNo, PaymentIdx, WalletHint                                                        string
	PaidTON, OriginalFeeTON, ChangeTON, PrincipalTON, OriginalUSDPerTON, PrincipalValueUSD string
	Estimate                                                                               chainassets.TONRefundEstimate
}

// A preview is not a grant. It never reserves merchant funds or creates a payout.
func (s *Service) PreviewMerchantTONRefund(ctx context.Context, chain *chainassets.Service, no string) (MerchantTONRefundPreview, error) {
	var empty MerchantTONRefundPreview
	if !s.RefundsEnabled() || !chain.SupportsMerchantTONPreview() {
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
	source, err := deposit.ReadMerchantTONRefundSource(ctx, s.store.conn, order, orderIdx)
	if err != nil {
		return empty, err
	}
	q := source.Snapshot
	estimate, err := chain.EstimateMerchantTONRefund(ctx, order.MerchantId, q)
	if err != nil {
		return empty, err
	}
	wallet := q.WalletAddress
	return MerchantTONRefundPreview{
		OrderNo: order.OrderNo, PaymentIdx: paymentIdx, WalletHint: wallet[:6] + "…" + wallet[len(wallet)-4:],
		PaidTON: q.PayQuantity, OriginalFeeTON: source.Charged.String(), ChangeTON: source.Change.String(), PrincipalTON: source.Principal.String(),
		OriginalUSDPerTON: q.USDPerCoin, PrincipalValueUSD: source.Principal.Mul(estimate.Rate).String(), Estimate: estimate,
	}, nil
}
