// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ReviewBaseShortfallLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReviewBaseShortfallLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReviewBaseShortfallLogic {
	return &ReviewBaseShortfallLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReviewBaseShortfallLogic) ReviewBaseShortfall(req *types.ReviewBaseShortfallRequest) (resp *types.MatchReceiptResponse, err error) {
	auth, e := bo.Authorized(l.ctx)
	if e != nil {
		return nil, e
	}
	in := bo.ReceiptMatch{EventIdx: req.Idx, RequestIdx: req.RequestIdx, Signature: req.Signature, Revision: req.Revision, Reason: req.Reason}
	if e = l.svcCtx.Backoffice.ReviewBaseShortfall(l.ctx, auth.Actor, in, req.PreviousIdx, req.TxSignature, req.Responsibility); e != nil {
		return nil, e
	}
	return &types.MatchReceiptResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.MatchReceiptData{EventIdx: req.Idx, RequestIdx: req.RequestIdx}}, nil
}
