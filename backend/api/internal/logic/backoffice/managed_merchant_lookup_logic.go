// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ManagedMerchantLookupLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewManagedMerchantLookupLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ManagedMerchantLookupLogic {
	return &ManagedMerchantLookupLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ManagedMerchantLookupLogic) ManagedMerchantLookup(req *types.ManagedMerchantLookupRequest) (resp *types.ManagedMerchantResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	p, totals, err := s.LookupManagedMerchant(l.ctx, a.Actor, req.By, req.Value)
	if err != nil {
		return nil, err
	}
	profile, err := onboardingData(s, p)
	if err != nil {
		return nil, err
	}
	accountIdx, err := s.Idx(domain.Merchant, p.AccountID)
	if err != nil {
		return nil, err
	}
	data := types.ManagedMerchantData{Profile: profile, AccountIdx: accountIdx, AccountStatus: p.AccountStatus,
		IncomeUsd: totals.Income.StringFixed(2), PayableUsd: totals.Payable.StringFixed(2), AvailableUsd: totals.Available.StringFixed(2),
		RefundHeldUsd: totals.RefundHeld.StringFixed(2), SettlementHeldUsd: totals.SettlementHeld.StringFixed(2)}
	return &types.ManagedMerchantResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
