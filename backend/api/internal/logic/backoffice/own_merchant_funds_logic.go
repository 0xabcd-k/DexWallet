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

type OwnMerchantFundsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOwnMerchantFundsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OwnMerchantFundsLogic {
	return &OwnMerchantFundsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OwnMerchantFundsLogic) OwnMerchantFunds() (resp *types.MerchantFundsResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	svc := l.svcCtx.Backoffice
	v, err := svc.OwnMerchantFunds(l.ctx, a.Actor)
	if err != nil {
		return nil, err
	}
	idx, err := svc.Idx(domain.MerchantProfile, v.MerchantID)
	if err != nil {
		return nil, err
	}
	data := types.MerchantFundsData{MerchantIdx: idx, IncomeUsd: v.Income.StringFixed(2), PayableUsd: v.Payable.StringFixed(2),
		RefundHeldUsd: v.RefundHeld.StringFixed(2), SettlementHeldUsd: v.SettlementHeld.StringFixed(2), AvailableUsd: v.Available.StringFixed(2),
		MinimumUsd: v.Minimum.StringFixed(2), AddressVersion: v.Address.Version, Network: v.Address.Network, AssetId: v.Address.AssetId,
		Address: v.Address.Address, CanQuote: v.CanQuote, CanApply: v.CanApply}
	return &types.MerchantFundsResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
