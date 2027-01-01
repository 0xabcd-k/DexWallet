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

type SupportHistoryLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSupportHistoryLogic(ctx context.Context, s *svc.ServiceContext) *SupportHistoryLogic {
	return &SupportHistoryLogic{ctx, s}
}
func (l *SupportHistoryLogic) SupportHistory(req *types.SupportHistoryRequest) (*types.SupportHistoryResponse, error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	if a.Claims == nil || a.Current == nil {
		return nil, apperror.New(apperror.Unauthenticated, nil)
	}
	page, err := l.svcCtx.Config.Support.History(l.ctx, a.Claims.Subject, req.Before)
	if err != nil {
		return nil, err
	}
	data := types.SupportHistoryData{Messages: make([]types.SupportMessage, len(page.Messages)), More: page.More, Resolved: page.Resolved}
	for i, m := range page.Messages {
		data.Messages[i] = types.SupportMessage(m)
	}
	return &types.SupportHistoryResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
