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

type ListSolSupplementsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListSolSupplementsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListSolSupplementsLogic {
	return &ListSolSupplementsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListSolSupplementsLogic) ListSolSupplements(req *types.SolSupplementListRequest) (resp *types.SolSupplementListResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	rows, more, e := l.svcCtx.Backoffice.ListSolSupplements(l.ctx, actor, req.Wallet, req.AssetId, req.ReadSignature, req.ReadUntil, req.Page)
	if e != nil {
		return nil, e
	}
	d := types.SolSupplementListData{Items: make([]types.SolSupplementItem, 0, len(rows)), HasMore: more}
	for _, v := range rows {
		d.Items = append(d.Items, supplementItem(v))
	}
	return &types.SolSupplementListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}

func supplementItem(v bo.ReceiptSupplement) types.SolSupplementItem {
	payment := func(p bo.ReceiptSupplementPayment) types.SolSupplementPayment {
		return types.SolSupplementPayment{EventIdx: p.EventIdx, Signature: p.Signature, Instruction: p.Instruction, Atoms: p.Atoms}
	}
	out := types.SolSupplementItem{RequestIdx: v.RequestIdx, ProposalIdx: v.ProposalIdx, MerchantIdx: v.MerchantIdx,
		Wallet: v.Wallet, Collector: v.Collector, AssetId: v.Asset, TotalAtoms: v.TotalAtoms, First: payment(v.First), Second: payment(v.Second), Confirmed: v.Confirmed}
	if v.Asset == chainassets.SolanaDevnetSOL {
		// Older App versions only read SOL and expect these native units.
		out.TotalLamports, out.First.Lamports, out.Second.Lamports = v.TotalAtoms, v.First.Atoms, v.Second.Atoms
	} else {
		out.Mint, _ = chainassets.SolanaTokenMint(v.Asset)
	}
	return out
}
