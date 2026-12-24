// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListTonSupplementsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListTonSupplementsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListTonSupplementsLogic {
	return &ListTonSupplementsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListTonSupplementsLogic) ListTonSupplements(req *types.TonSupplementListRequest) (resp *types.TonSupplementListResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	rows, more, e := l.svcCtx.Backoffice.ListTONSupplements(l.ctx, actor, req.Wallet, req.AssetId, req.PublicKey, req.ReadSignature, req.ReadUntil, req.Page)
	if e != nil {
		return nil, e
	}
	d := types.TonSupplementListData{Items: make([]types.TonSupplementItem, 0, len(rows)), HasMore: more}
	for _, v := range rows {
		d.Items = append(d.Items, tonSupplementItem(v))
	}
	return &types.TonSupplementListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}

func tonSupplementItem(v bo.ReceiptSupplement) types.TonSupplementItem {
	payment := func(p bo.ReceiptSupplementPayment) types.TonSupplementPayment {
		return types.TonSupplementPayment{EventIdx: p.EventIdx, TxHash: p.Signature, Atoms: p.Atoms}
	}
	out := types.TonSupplementItem{RequestIdx: v.RequestIdx, ProposalIdx: v.ProposalIdx, MerchantIdx: v.MerchantIdx,
		Wallet: v.Wallet, Collector: v.Collector, Memo: v.Memo, AssetId: v.Asset, TotalAtoms: v.TotalAtoms, First: payment(v.First), Second: payment(v.Second), Confirmed: v.Confirmed}
	if v.Asset == chainassets.TONDepositTestUSDT {
		out.Master = chainassets.TONDepositTestMaster
	}
	return out
}
