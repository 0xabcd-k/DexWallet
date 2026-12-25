// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListSolShortfallsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListSolShortfallsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListSolShortfallsLogic {
	return &ListSolShortfallsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListSolShortfallsLogic) ListSolShortfalls(req *types.SolShortfallListRequest) (resp *types.SolShortfallListResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	access := bo.ShortfallAccess{AssetID: req.AssetId, Wallet: req.Wallet, Until: req.ReadUntil, Signature: req.ReadSignature}
	rows, more, e := l.svcCtx.Backoffice.ListSolShortfalls(l.ctx, actor, access, req.Page)
	if e != nil {
		return nil, e
	}
	d := types.SolShortfallListData{Items: make([]types.SolShortfallItem, 0, len(rows)), HasMore: more}
	for _, v := range rows {
		d.Items = append(d.Items, shortfallItem(v))
	}
	return &types.SolShortfallListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}

func shortfallItem(v bo.SolShortfall) types.SolShortfallItem {
	return types.SolShortfallItem{AttemptIdx: v.AttemptIdx, RequestIdx: v.RequestIdx, MerchantIdx: v.MerchantIdx, Wallet: v.Wallet, Collector: v.Collector,
		FirstSignature: v.FirstSignature, FirstInstruction: v.FirstInstruction,
		AssetId: v.AssetID, Mint: v.Mint, TokenUsd: v.TokenUSD, TotalAtoms: v.TotalAtoms, FirstAtoms: v.FirstAtoms, DueAtoms: v.DueAtoms, TotalLamports: v.TotalLamports, FirstLamports: v.FirstLamports, DueLamports: v.DueLamports, ExpiresAt: v.ExpiresAt,
		Responsibility: v.Responsibility, State: v.State, PriorUsd: v.PriorUSD, ChargedUsd: v.ChargedUSD, TxSignature: v.TxSignature,
		Sponsor: v.Sponsor, Blockhash: v.Blockhash, FeeLamports: v.FeeLamports, FeeUsd: v.FeeUSD, SolUsd: v.SOLUSD, ValidUntil: v.ValidUntil, ExecutionEnabled: v.ExecutionEnabled}
}
