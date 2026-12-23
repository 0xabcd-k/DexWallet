// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/zeromicro/go-zero/core/logx"
)

type ManagedUserEntriesLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewManagedUserEntriesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ManagedUserEntriesLogic {
	return &ManagedUserEntriesLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ManagedUserEntriesLogic) ManagedUserEntries(req *types.ManagedUserEntriesRequest) (resp *types.AccountEntriesResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	u, err := l.svcCtx.Backoffice.ProductUser(l.ctx, a.Actor, req.Idx)
	if err != nil {
		return nil, err
	}
	filter := types.AccountEntriesRequest{Kind: req.Kind, Before: req.Before, Limit: req.Limit}
	return account.ReadEntries(l.ctx, l.svcCtx, u.Id, filter, false)
}
