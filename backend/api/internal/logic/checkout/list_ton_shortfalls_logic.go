// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/zeromicro/go-zero/core/logx"
)

type ListTonShortfallsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListTonShortfallsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListTonShortfallsLogic {
	return &ListTonShortfallsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListTonShortfallsLogic) ListTonShortfalls(req *types.TonShortfallListRequest) (resp *types.TonShortfallListResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	access := bo.ShortfallAccess{PublicKey: req.PublicKey, AssetID: req.AssetId, Wallet: req.Wallet, Until: req.ReadUntil, Signature: req.ReadSignature}
	rows, more, e := l.svcCtx.Backoffice.ListTONShortfalls(l.ctx, actor, access, req.Page)
	if e != nil {
		return nil, e
	}
	d := types.TonShortfallListData{Items: make([]types.TonShortfallItem, 0, len(rows)), HasMore: more}
	for _, v := range rows {
		d.Items = append(d.Items, tonShortfallItem(v))
	}
	return &types.TonShortfallListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}

func tonShortfallItem(v bo.Shortfall) types.TonShortfallItem {
	item := types.TonShortfallItem{AttemptIdx: v.AttemptIdx, RequestIdx: v.RequestIdx, MerchantIdx: v.MerchantIdx, Wallet: v.Wallet, Collector: v.Collector,
		FirstSignature: v.FirstSignature, FirstInstruction: v.FirstInstruction,
		AssetId: v.AssetID, TotalAtoms: v.TotalAtoms, FirstAtoms: v.FirstAtoms, DueAtoms: v.DueAtoms, ExpiresAt: v.ExpiresAt,
		Responsibility: v.Responsibility, State: v.State, PriorUsd: v.PriorUSD, ChargedUsd: v.ChargedUSD, TxSignature: v.TxSignature,
		Memo: v.Memo, ReceiveHash: v.ReceiveHash, FeeUsd: v.FeeUSD, Digest: v.Digest, ValidUntil: v.ValidUntil, ExecutionEnabled: v.ExecutionEnabled}
	if p := v.TON; p != nil {
		t := p.Terms
		item.FeeCapNano, item.WalletPaidNano = strconv.FormatInt(p.GasNano, 10), strconv.FormatInt(p.WalletPaidNano, 10)
		item.RelayNano, item.SurplusNano = strconv.FormatInt(p.RelayNano, 10), strconv.FormatInt(p.SurplusNano, 10)
		item.TonUsd, item.AssetUsd = p.TONUSD, p.AssetUSD
		item.UserKey, item.PlatformKey = t.UserKey, t.PlatformKey
		item.UserSeqno, item.PlatformSeqno = int64(t.UserSeqno), int64(t.PlatformSeqno)
		item.JettonWalletCode, item.AuthorizationHash, item.EmulatedHash = t.JettonWalletCode, t.AuthorizationHash, p.EmulatedHash
		item.QuotedAt, item.ValidBefore = p.QuotedAt, int64(t.ValidUntil)
	}
	return item
}
