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

type PreviewMerchantCombinedUsdcLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantCombinedUsdcLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantCombinedUsdcLogic {
	return &PreviewMerchantCombinedUsdcLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantCombinedUsdcLogic) PreviewMerchantCombinedUsdc(req *types.MerchantCombinedUsdcPreviewRequest) (resp *types.MerchantCombinedUsdcPreviewResponse, err error) {
	return combinedUsdcQuote(l.ctx, l.svcCtx, req, false)
}

func combinedUsdcQuote(ctx context.Context, services *svc.ServiceContext, req *types.MerchantCombinedUsdcPreviewRequest, includeOffer bool) (*types.MerchantCombinedUsdcPreviewResponse, error) {
	a, err := httpapi.Authorized(ctx)
	if err != nil {
		return nil, err
	}
	s := services.Backoffice
	if s == nil || services.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.PreviewCombinedSol(ctx, services.ChainAssets, a.Actor, req.ShareToken, req.BalanceUsd, req.WalletAddress, chainassets.SolanaDevnetUSDC, includeOffer)
	if err != nil {
		return nil, err
	}
	e := q.Estimate
	data := types.MerchantCombinedUsdcPreviewData{
		QuoteIdx: q.QuoteIdx, OrderIdx: q.OrderIdx, WalletAddress: req.WalletAddress, AmountUsd: q.OrderUSD.StringFixed(2),
		BalanceUsd: q.BalanceUSD.StringFixed(2), ChainUsd: q.ChainUSD.StringFixed(2), UsdPerSol: e.Snapshot.GasUSDPerCoin,
		UsdPerUsdc: e.Snapshot.USDPerCoin, FeeUsdc: e.Payment.FeeQuantity.String(), PlatformFundingSol: e.Snapshot.AccountFunding,
		PrincipalUsdc: e.Payment.Principal.String(), EstimatedFeeSol: e.Snapshot.EstimatedGas, MaxFeeSol: e.Snapshot.MaxGas, TotalUsdc: e.Snapshot.PayQuantity,
		FailureFeeCapUsd: e.FailureCapUSD.StringFixed(2), RequiredUsd: q.RequiredUSD.StringFixed(2),
		InsufficientUsd: q.InsufficientUSD, InsufficientUsdc: e.InsufficientAsset, ExpiresAt: e.ExpiresAt,
	}
	return &types.MerchantCombinedUsdcPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: data}, nil
}
