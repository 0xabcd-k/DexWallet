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

type AdminReceiptReconciliationLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminReceiptReconciliationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminReceiptReconciliationLogic {
	return &AdminReceiptReconciliationLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AdminReceiptReconciliationLogic) AdminReceiptReconciliation(req *types.AdminReceiptReconciliationRequest) (resp *types.AdminReceiptReconciliationResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	report, err := l.svcCtx.Backoffice.AdminReceiptReconciliation(l.ctx, a.Actor, req.Scope, req.Page)
	if err != nil {
		return nil, err
	}
	data := types.AdminReceiptReconciliationData{AsOf: report.AsOf.UnixMilli(), Count: report.Count, IssueCount: report.IssueCount, HasMore: report.HasMore,
		Totals: make([]types.ReceiptReconciliationTotal, 0, len(report.Totals)), Items: make([]types.ReceiptReconciliationItem, 0, len(report.Items))}
	for _, v := range report.Totals {
		data.Totals = append(data.Totals, types.ReceiptReconciliationTotal{Network: v.Network, AssetId: v.AssetID, Mint: v.Mint, Decimals: v.Decimals,
			External: receiptAmounts(v.External), InternalAtoms: v.Internal.String(), ManagedAtoms: v.Managed.String(), EventCount: v.EventCount, IssueCount: v.IssueCount})
	}
	for _, v := range report.Items {
		data.Items = append(data.Items, types.ReceiptReconciliationItem{Network: v.Network, AssetId: v.AssetID, Mint: v.Mint, Decimals: v.Decimals,
			EventIdx: v.EventIdx, RequestIdx: v.RequestIdx, PartnerIdx: v.PartnerIdx, Signature: v.Signature, EventKind: v.EventKind, Position: v.Position,
			Source: v.Source, Amounts: receiptAmounts(v.Amounts), Issues: v.Issues, CanReview: v.CanReview})
	}
	return &types.AdminReceiptReconciliationResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}

func receiptAmounts(a domain.ReceiptAmounts) types.ReceiptAmounts {
	return types.ReceiptAmounts{ReceivedAtoms: a.Received.String(), AllocatedAtoms: a.Allocated.String(), RefundedAtoms: a.Refunded.String(),
		ChargedAtoms: a.Charged.String(), PendingAtoms: a.Pending.String(), ReservedAtoms: a.Reserved.String(), DifferenceAtoms: a.Difference.String()}
}
