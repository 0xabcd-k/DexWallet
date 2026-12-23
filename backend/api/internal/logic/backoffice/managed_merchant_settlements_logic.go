// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ManagedMerchantSettlementsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewManagedMerchantSettlementsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ManagedMerchantSettlementsLogic {
	return &ManagedMerchantSettlementsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ManagedMerchantSettlementsLogic) ManagedMerchantSettlements(req *types.ManagedMerchantSettlementsRequest) (resp *types.SolSettlementListResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	rows, err := s.ManagedMerchantSettlements(l.ctx, a.Actor, req.MerchantIdx, req.Page, req.SettlementIdx)
	if err != nil {
		return nil, err
	}
	return settlementListReply(l.ctx, s, rows)
}
