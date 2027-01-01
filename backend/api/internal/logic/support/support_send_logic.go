// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package support

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
)

type SupportSendLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSupportSendLogic(ctx context.Context, s *svc.ServiceContext) *SupportSendLogic {
	return &SupportSendLogic{ctx, s}
}
func (l *SupportSendLogic) SupportSend(req *types.SupportSendRequest) (*types.SupportSendResponse, error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	if a.Claims == nil || a.Current == nil {
		return nil, apperror.New(apperror.Unauthenticated, nil)
	}
	m, err := l.svcCtx.Config.Support.Send(l.ctx, a.Claims.Subject, a.Current.Nickname, req.MessageIdx, req.Content)
	if err != nil {
		return nil, err
	}
	return &types.SupportSendResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.SupportMessage(m)}, nil
}
