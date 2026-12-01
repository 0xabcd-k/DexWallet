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

type ReviewSettlementAddressLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReviewSettlementAddressLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReviewSettlementAddressLogic {
	return &ReviewSettlementAddressLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReviewSettlementAddressLogic) ReviewSettlementAddress(req *types.ReviewSettlementAddressRequest) (resp *types.SettlementAddressResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	row, err := s.ReviewSettlementAddress(l.ctx, a.Actor, l.svcCtx.ChainAssets, req.MerchantIdx, req.Version, req.Decision, req.Reason)
	return addressReply(l.ctx, s, row, err)
}
