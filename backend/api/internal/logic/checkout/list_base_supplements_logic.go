// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListBaseSupplementsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListBaseSupplementsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListBaseSupplementsLogic {
	return &ListBaseSupplementsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListBaseSupplementsLogic) ListBaseSupplements(req *types.BaseSupplementListRequest) (resp *types.BaseSupplementListResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	rows, more, e := l.svcCtx.Backoffice.ListBaseSupplements(l.ctx, actor, req.Wallet, req.AssetId, req.ReadSignature, req.ReadUntil, req.Page)
	if e != nil {
		return nil, e
	}
	d := types.BaseSupplementListData{Items: make([]types.BaseSupplementItem, 0, len(rows)), HasMore: more}
	for _, v := range rows {
		d.Items = append(d.Items, baseSupplementItem(v))
	}
	return &types.BaseSupplementListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}

func baseSupplementItem(v bo.ReceiptSupplement) types.BaseSupplementItem {
	payment := func(p bo.ReceiptSupplementPayment) types.BaseSupplementPayment {
		return types.BaseSupplementPayment{EventIdx: p.EventIdx, TxHash: p.Signature, LogIndex: p.Instruction, Atoms: p.Atoms}
	}
	out := types.BaseSupplementItem{RequestIdx: v.RequestIdx, ProposalIdx: v.ProposalIdx, MerchantIdx: v.MerchantIdx,
		Wallet: v.Wallet, Collector: v.Collector, AssetId: v.Asset, TotalAtoms: v.TotalAtoms, First: payment(v.First), Second: payment(v.Second), Confirmed: v.Confirmed}
	if v.Asset == baseusdc.AssetID {
		out.Contract = strings.ToLower(baseusdc.SepoliaContract)
	}
	return out
}
