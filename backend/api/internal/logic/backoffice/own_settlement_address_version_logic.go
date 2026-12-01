// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/zeromicro/go-zero/core/logx"
)

type OwnSettlementAddressVersionLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOwnSettlementAddressVersionLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OwnSettlementAddressVersionLogic {
	return &OwnSettlementAddressVersionLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OwnSettlementAddressVersionLogic) OwnSettlementAddressVersion(req *types.SettlementAddressVersionRequest) (resp *types.SettlementAddressResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	row, err := s.OwnSettlementAddressVersion(l.ctx, a.Actor, req.Version)
	return addressReply(l.ctx, s, row, err)
}
