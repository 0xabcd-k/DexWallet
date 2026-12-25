// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ReviewSurplusLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReviewSurplusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReviewSurplusLogic {
	return &ReviewSurplusLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReviewSurplusLogic) ReviewSurplus(req *types.ReviewSurplusRequest) (resp *types.MatchReceiptResponse, err error) {
	auth, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	err = l.svcCtx.Backoffice.ReviewSurplus(l.ctx, auth.Actor, domain.ReceiptMatch{
		ReturnKind: req.ReturnKind, EventIdx: req.Idx, RequestIdx: req.RequestIdx, Signature: req.Signature, Revision: req.Revision, Reason: req.Reason,
	}, req.ReturnSignature, req.Responsibility)
	if err != nil {
		return nil, err
	}
	return &types.MatchReceiptResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx),
		Data: types.MatchReceiptData{EventIdx: req.Idx, RequestIdx: req.RequestIdx}}, nil
}
