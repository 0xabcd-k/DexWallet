// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/zeromicro/go-zero/core/logx"
)

type SubmitSettlementAddressLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSubmitSettlementAddressLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SubmitSettlementAddressLogic {
	return &SubmitSettlementAddressLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *SubmitSettlementAddressLogic) SubmitSettlementAddress(req *types.SubmitSettlementAddressRequest) (resp *types.SettlementAddressResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	row, err := s.SubmitSettlementAddress(l.ctx, a.Actor, l.svcCtx.ChainAssets, req.MerchantIdx, req.ExpectedVersion, chainassets.TargetInput{Network: req.Network, AssetID: req.AssetId, Address: req.Address})
	return addressReply(l.ctx, s, row, err)
}
