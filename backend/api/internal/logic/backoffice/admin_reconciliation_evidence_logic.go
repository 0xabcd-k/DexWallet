// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/zeromicro/go-zero/core/logx"
)

type AdminReconciliationEvidenceLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminReconciliationEvidenceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminReconciliationEvidenceLogic {
	return &AdminReconciliationEvidenceLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AdminReconciliationEvidenceLogic) AdminReconciliationEvidence(req *types.AdminReconciliationEvidenceRequest) (resp *types.AdminReconciliationEvidenceResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	rows, more, err := s.AdminReconciliationEvidence(l.ctx, a.Actor, req.Kind, req.Idx, req.Page)
	if err != nil {
		return nil, err
	}
	data := types.AdminReconciliationEvidenceData{Items: make([]types.ReconciliationLine, 0, len(rows)), HasMore: more}
	for _, r := range rows {
		item := types.ReconciliationLine{BusinessType: r.BusinessType, OrderNo: r.OrderNo, Action: r.Action, At: r.At.UnixMilli(),
			AmountUsd: r.Amount.StringFixed(2), Account: r.Account}
		if item.VoucherIdx, err = s.Idx(domain.VoucherRealm, r.VoucherID); err != nil {
			return nil, err
		}
		if item.UserIdx, err = s.Idx(domain.Product, r.UserID); err != nil {
			return nil, err
		}
		if r.DepositOrderIdx != "" {
			item.BusinessIdx = r.DepositOrderIdx
		} else if req.Kind == domain.ReconcileSettlementHeld || req.Kind == domain.ReconcileRefundHeld {
			item.BusinessIdx, err = s.ReconciliationIdx(r.BusinessType, r.BusinessID)
		} else if k, known := account.BusinessType(r.BusinessType).IDKind(); known {
			codec, e := idcodec.New(l.svcCtx.Config.IDSecret, k)
			if e != nil {
				return nil, e
			}
			item.BusinessIdx, err = codec.Encode(r.BusinessID)
		}
		if err != nil {
			return nil, err
		}
		data.Items = append(data.Items, item)
	}
	return &types.AdminReconciliationEvidenceResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
