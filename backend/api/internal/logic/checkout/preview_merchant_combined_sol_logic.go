// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type PreviewMerchantCombinedSolLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantCombinedSolLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantCombinedSolLogic {
	return &PreviewMerchantCombinedSolLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantCombinedSolLogic) PreviewMerchantCombinedSol(req *types.MerchantCombinedSolPreviewRequest) (resp *types.MerchantCombinedSolPreviewResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.PreviewCombinedSol(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.BalanceUsd, req.WalletAddress, chainassets.SolanaDevnetSOL, req.IncludeOffer)
	if err != nil {
		return nil, err
	}
	e := q.Estimate
	data := types.MerchantCombinedSolPreviewData{
		QuoteIdx: q.QuoteIdx, OrderIdx: q.OrderIdx, WalletAddress: req.WalletAddress, AmountUsd: q.OrderUSD.StringFixed(2),
		BalanceUsd: q.BalanceUSD.StringFixed(2), ChainUsd: q.ChainUSD.StringFixed(2), UsdPerSol: e.Snapshot.GasUSDPerCoin,
		PrincipalSol: e.Payment.Principal.String(), EstimatedFeeSol: e.Snapshot.EstimatedGas, MaxFeeSol: e.Snapshot.MaxGas, TotalSol: e.Snapshot.PayQuantity,
		FailureFeeCapUsd: e.FailureCapUSD.StringFixed(2), RequiredUsd: q.RequiredUSD.StringFixed(2),
		InsufficientUsd: q.InsufficientUSD, InsufficientSol: e.InsufficientAsset, ExpiresAt: e.ExpiresAt,
	}
	return &types.MerchantCombinedSolPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
