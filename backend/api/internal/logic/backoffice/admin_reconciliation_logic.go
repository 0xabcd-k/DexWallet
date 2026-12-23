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

type AdminReconciliationLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminReconciliationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminReconciliationLogic {
	return &AdminReconciliationLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AdminReconciliationLogic) AdminReconciliation(req *types.AdminReconciliationRequest) (resp *types.AdminReconciliationResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	totals, rows, err := s.AdminReconciliation(l.ctx, a.Actor, req.Scope, req.Page)
	if err != nil {
		return nil, err
	}
	data := types.AdminReconciliationData{
		AsOf: totals.AsOf.UnixMilli(), AvailableUsd: totals.Available.StringFixed(2), HeldUsd: totals.Held.StringFixed(2),
		RewardUsd: totals.Reward.StringFixed(2), PayableUsd: totals.Payable.StringFixed(2),
		RefundHeldUsd: totals.RefundHeld.StringFixed(2), SettlementHeldUsd: totals.SettlementHeld.StringFixed(2),
		User: totals.User, Merchant: totals.Merchant, Document: totals.Document, Voucher: totals.Voucher,
		Items: make([]types.AdminReconciliationItem, 0, len(rows)),
	}
	for _, r := range rows {
		data.Items = append(data.Items, types.AdminReconciliationItem{
			Kind: r.Kind, Idx: r.Idx, OrderNo: r.OrderNo, MerchantIdx: r.MerchantIdx,
			RecordedUsd: r.Recorded.StringFixed(2), ExpectedUsd: r.Expected.StringFixed(2),
			DifferenceUsd: r.Recorded.Sub(r.Expected).StringFixed(2),
		})
	}
	return &types.AdminReconciliationResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
