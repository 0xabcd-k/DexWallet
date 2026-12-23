// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/zeromicro/go-zero/core/logx"
)

type ManagedUserLookupLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewManagedUserLookupLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ManagedUserLookupLogic {
	return &ManagedUserLookupLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ManagedUserLookupLogic) ManagedUserLookup(req *types.ManagedUserLookupRequest) (resp *types.ManagedUserLookupResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	u, err := s.LookupProductUser(l.ctx, a.Actor, req.By, req.Value)
	if err != nil {
		return nil, err
	}
	idx, err := s.Idx(domain.Product, u.ID)
	if err != nil {
		return nil, err
	}
	parent, err := s.Idx(domain.Product, u.ParentID)
	if err != nil {
		return nil, err
	}
	balances, err := account.ReadBalances(l.ctx, l.svcCtx, u.ID)
	if err != nil {
		return nil, err
	}
	data := types.ManagedUserDetails{
		Restrictions: restrictionData(u.RestrictionRevision, u.Restrictions),
		Idx:          idx, Nickname: u.Nickname, Status: u.Status, CreatedAt: u.CreatedAt.UnixMilli(),
		Email: u.Email, TelegramId: u.TelegramID, TelegramUsername: u.TelegramUsername,
		ProProgress: u.ProProgress.String(), ParentIdx: parent, DirectReferrals: u.DirectReferrals,
		CompletedTasks: u.CompletedTasks, Accounts: balances.Accounts,
	}
	if u.ProUnlockedAt.Valid {
		data.ProUnlockedAt = u.ProUnlockedAt.Time.UnixMilli()
	}
	if u.RestrictedUntil.Valid {
		data.RestrictedUntil = u.RestrictedUntil.Time.UnixMilli()
	}
	return &types.ManagedUserLookupResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
