// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type AssignPaymentReviewLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssignPaymentReviewLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssignPaymentReviewLogic {
	return &AssignPaymentReviewLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AssignPaymentReviewLogic) AssignPaymentReview(req *types.AssignPaymentReviewRequest) (resp *types.AssignPaymentReviewResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	target := domain.ReviewTarget{OrderIdx: req.OrderIdx, QuoteIdx: req.QuoteIdx, EventIdx: req.EventIdx}
	err = l.svcCtx.Backoffice.AssignPaymentReview(l.ctx, a.Actor, target, req.Signature, req.Revision, paymentreview.Assignment{
		Owner: req.Owner, MissingEvidence: req.MissingEvidence, NextCheck: time.UnixMilli(req.NextCheckAt).UTC(),
	})
	if err != nil {
		return nil, err
	}
	return &types.AssignPaymentReviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.AssignPaymentReviewData{Revision: req.Revision + 1}}, nil
}
