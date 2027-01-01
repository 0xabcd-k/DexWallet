// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package support

import (
	"context"
	"errors"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	usermodel "github.com/0xabcd-k/DexWallet/backend/model/user"
)

type SupportStatusLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSupportStatusLogic(ctx context.Context, s *svc.ServiceContext) *SupportStatusLogic {
	return &SupportStatusLogic{ctx, s}
}
func (l *SupportStatusLogic) SupportStatus() (*types.SupportStatusResponse, error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	cfg := l.svcCtx.Config.Support
	if !cfg.Enabled() {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	row, err := l.svcCtx.SupportReplies.FindOneByProjectIdxUserId(l.ctx, cfg.ProjectIdx, a.Actor.UserID)
	if err != nil && !errors.Is(err, usermodel.ErrNotFound) {
		return nil, err
	}
	var data types.SupportStatusData
	if row != nil {
		data.LatestReplyIdx = row.LatestReplyIdx
	}
	return &types.SupportStatusResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
