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

type AssignExceptionLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssignExceptionLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssignExceptionLogic {
	return &AssignExceptionLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AssignExceptionLogic) AssignException(req *types.AssignExceptionRequest) (resp *types.AssignPaymentReviewResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	err = l.svcCtx.Backoffice.AssignException(l.ctx, a.Actor, req.Kind, req.Idx, req.Signature, req.Revision, paymentreview.Assignment{
		Owner: req.Owner, MissingEvidence: req.MissingEvidence, NextCheck: time.UnixMilli(req.NextCheckAt).UTC(),
	})
	if err != nil {
		return nil, err
	}
	return &types.AssignPaymentReviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.AssignPaymentReviewData{Revision: req.Revision + 1}}, nil
}
