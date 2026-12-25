// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/shopspring/decimal"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type AdminPaymentReviewLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminPaymentReviewLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminPaymentReviewLogic {
	return &AdminPaymentReviewLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AdminPaymentReviewLogic) AdminPaymentReview(req *types.AdminPaymentReviewRequest) (resp *types.AdminPaymentReviewResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	target := domain.ReviewTarget{OrderIdx: req.OrderIdx, QuoteIdx: req.QuoteIdx, EventIdx: req.EventIdx}
	r, err := l.svcCtx.Backoffice.AdminPaymentReview(l.ctx, a.Actor, target)
	if err != nil {
		return nil, err
	}
	usd := func(n decimal.NullDecimal) string {
		if n.Valid {
			return n.Decimal.StringFixed(2)
		}
		return ""
	}
	d := types.AdminPaymentReviewData{
		SolCreditState: r.SolCreditState, NetworkFeeSol: r.NetworkFeeSol, FinalizedSlot: r.FinalizedSlot, ChainUsd: r.ChainUSD,
		OrderIdx: req.OrderIdx, OrderNo: r.OrderNo, MerchantIdx: r.MerchantIdx, MerchantName: r.MerchantName, UserIdx: r.UserIdx, QuoteIdx: r.QuoteIdx, EventIdx: req.EventIdx,
		AmountUsd: r.Amount.StringFixed(2), CreatedAt: r.CreatedAt.UnixMilli(), ExpiresAt: r.ExpiresAt.UnixMilli(), AsOf: r.AsOf.UnixMilli(),
		AssetId: r.Asset, ExpectedAssetId: r.Terms.AssetID, ExpectedQuantity: r.Terms.PayQuantity, Wallet: r.Terms.WalletAddress, Recipient: r.Terms.Recipient,
		BalanceUsd: usd(r.Balance), PrincipalHeldUsd: usd(r.Principal), FailureHeldUsd: usd(r.Failure), ChangeHeldUsd: usd(r.Change), ReturnHeldUsd: usd(r.ReturnFee), FundingHeldUsd: usd(r.Funding),
		ExecutionState: r.Execution, Signature: r.Signature, CheckedSlot: r.CheckedSlot, LastValidHeight: r.LastValidHeight,
		CanAssign: r.ReviewSource > 0, History: make([]types.PaymentReviewNote, 0, len(r.History)),
		ReceiptState: r.ReceiptState, Responsibility: r.Responsibility, Reason: r.Reason, ReceiptSignature: r.ReceiptSignature, EventKind: r.EventKind,
		Position: r.Position, Network: r.Network, Slot: r.Slot, Sender: r.Sender, Receiver: r.Receiver, Quantity: r.Quantity,
	}
	if r.ObservedAt.Valid {
		d.ObservedAt = r.ObservedAt.Time.UnixMilli()
	}
	if r.ReviewAfter.Valid {
		d.ReviewAfter = r.ReviewAfter.Time.UnixMilli()
	}
	for _, v := range r.History {
		d.History = append(d.History, types.PaymentReviewNote{Revision: v.Revision, Owner: v.OwnerName, Operator: v.OperatorName, MissingEvidence: v.MissingEvidence, NextCheckAt: v.NextCheckAt.UnixMilli(), CreatedAt: v.CreatedAt.UnixMilli()})
	}
	return &types.AdminPaymentReviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}
