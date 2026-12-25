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

type AdminExceptionsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminExceptionsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminExceptionsLogic {
	return &AdminExceptionsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AdminExceptionsLogic) AdminExceptions(req *types.AdminExceptionsRequest) (resp *types.AdminExceptionsResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	rows, more, snapshot, err := l.svcCtx.Backoffice.AdminExceptionsByEvent(l.ctx, a.Actor, req.Scope, req.Page, req.DueOnly, req.EventIdx)
	if err != nil {
		return nil, err
	}
	d := types.AdminExceptionsData{AsOf: snapshot.AsOf.UnixMilli(), Liabilities: make([]types.ReceiptLiability, 0, len(snapshot.Liabilities)), HasMore: more, Items: make([]types.AdminExceptionItem, 0, len(rows))}
	for _, total := range snapshot.Liabilities {
		d.Liabilities = append(d.Liabilities, types.ReceiptLiability{Network: total.Network, AssetId: total.AssetID, Quantity: total.Quantity, EventCount: total.EventCount})
	}
	for _, r := range rows {
		item := types.AdminExceptionItem{
			DepositOrderIdx: r.DepositOrderIdx, PayerIdx: r.PayerIdx, UsdPerCoin: r.USDPerCoin, GasUsdPerCoin: r.GasUSDPerCoin, GasUsd: r.GasUSD, FeeSol: r.FeeSol, CanCredit: r.CanCredit,
			RequestIdx: r.RequestIdx, LiabilityQuantity: r.LiabilityQuantity, CanMatch: r.CanMatch,
			ReturnKind: r.ReturnKind, CanReviewReturn: r.CanReviewReturn, ReturnState: r.ReturnState, ReturnSignature: r.ReturnSignature, ReturnFee: r.ReturnFee, ReturnCharged: r.ReturnCharged, ReturnFunding: r.ReturnFunding, ReturnResponsibility: r.ReturnResponsibility,
			ShortfallIdx: r.ShortfallIdx, ShortfallState: r.ShortfallState, ShortfallSignature: r.ShortfallSignature, CanReviewShortfall: r.CanReviewShortfall,
			ReceiptMint: r.ReceiptMint, ShortQuantity: r.ShortQuantity, CanPrepareSupplement: r.CanPrepareSupplement, SupplementPartnerIdx: r.SupplementPartnerIdx,
			CanAllocate: r.CanAllocate, AllocatedQuantity: r.AllocatedQuantity, ExcessQuantity: r.ExcessQuantity,
			Kind: r.Kind, Idx: r.Idx, Signature: r.Signature, AssetId: r.Asset, Recipient: r.Recipient, CreatedAt: r.CreatedAt.UnixMilli(), Issues: r.Issues,
			UserIdx: r.UserIdx, MerchantIdx: r.MerchantIdx, OrderNo: r.OrderNo, AmountUsd: r.AmountUSD, Quantity: r.Quantity,
			Sender: r.Sender, Network: r.Network, EventKind: r.EventKind, Position: r.Position, Slot: r.Slot, IncludedAt: r.IncludedAt,
			OpensAt: r.OpensAt, ExpiresAt: r.ExpiresAt, ExpectedAssetId: r.ExpectedAsset, ExpectedAtoms: r.ExpectedAtoms,
			ExpectedQuantity: r.ExpectedQuantity, ExpectedSender: r.ExpectedSender, MatchedEventIdx: r.MatchedEventIdx,
			Revision: r.Revision, Owner: r.Owner, Operator: r.Operator, MissingEvidence: r.MissingEvidence,
		}
		if r.NextCheck.Valid {
			item.NextCheckAt = r.NextCheck.Time.UnixMilli()
		}
		d.Items = append(d.Items, item)
	}
	return &types.AdminExceptionsResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}
