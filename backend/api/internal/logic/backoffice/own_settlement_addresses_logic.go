// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/zeromicro/go-zero/core/logx"
)

type OwnSettlementAddressesLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOwnSettlementAddressesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OwnSettlementAddressesLogic {
	return &OwnSettlementAddressesLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OwnSettlementAddressesLogic) OwnSettlementAddresses() (resp *types.MerchantSettlementAddressesResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	result, err := s.OwnSettlementAddresses(l.ctx, a.Actor)
	if err != nil {
		return nil, err
	}
	idx, err := s.Idx(domain.MerchantProfile, result.MerchantID)
	if err != nil {
		return nil, err
	}
	versions, err := addressItems(s, result.Versions)
	if err != nil {
		return nil, err
	}
	assets := make([]types.SettlementAssetOption, 0)
	for _, item := range domain.SettlementAssets(l.svcCtx.ChainAssets) {
		assets = append(assets, types.SettlementAssetOption{Network: item.Network, AssetId: item.AssetID, Symbol: item.Symbol})
	}
	data := types.MerchantSettlementAddressesData{MerchantIdx: idx, CanSubmit: result.CanSubmit, CurrentVersion: result.CurrentVersion, LatestVersion: result.LatestVersion, Versions: versions, Assets: assets}
	return &types.MerchantSettlementAddressesResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
