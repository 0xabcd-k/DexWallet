// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/zeromicro/go-zero/core/logx"
)

type PreviewMerchantCombinedSolTokenLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantCombinedSolTokenLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantCombinedSolTokenLogic {
	return &PreviewMerchantCombinedSolTokenLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantCombinedSolTokenLogic) PreviewMerchantCombinedSolToken(req *types.MerchantCombinedSolTokenPreviewRequest) (resp *types.MerchantCombinedSolTokenPreviewResponse, err error) {
	return combinedSolTokenQuote(l.ctx, l.svcCtx, req, false)
}

func combinedSolTokenQuote(ctx context.Context, services *svc.ServiceContext, req *types.MerchantCombinedSolTokenPreviewRequest, includeOffer bool) (*types.MerchantCombinedSolTokenPreviewResponse, error) {
	a, err := httpapi.Authorized(ctx)
	if err != nil {
		return nil, err
	}
	s, chain := services.Backoffice, services.ChainAssets
	if s == nil || chain == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	mint, ok := chainassets.SolanaTokenMint(req.AssetId)
	if !ok || req.AssetId != chain.MerchantTestUSDTAssetID() {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	q, err := s.PreviewCombinedSol(ctx, chain, a.Actor, req.ShareToken, req.BalanceUsd, req.WalletAddress, req.AssetId, includeOffer)
	if err != nil {
		return nil, err
	}
	e := q.Estimate
	data := types.MerchantCombinedSolTokenPreviewData{
		QuoteIdx: q.QuoteIdx, OrderIdx: q.OrderIdx, WalletAddress: e.Snapshot.WalletAddress, AmountUsd: q.OrderUSD.StringFixed(2),
		BalanceUsd: q.BalanceUSD.StringFixed(2), ChainUsd: q.ChainUSD.StringFixed(2),
		AssetId: e.Snapshot.AssetID, Mint: mint, UsdPerToken: e.Snapshot.USDPerCoin, UsdPerSol: e.Snapshot.GasUSDPerCoin,
		PrincipalToken: e.Payment.Principal.String(), FeeToken: e.Payment.FeeQuantity.String(), TotalToken: e.Snapshot.PayQuantity,
		EstimatedFeeSol: e.Snapshot.EstimatedGas, MaxFeeSol: e.Snapshot.MaxGas, PlatformFundingSol: e.Snapshot.AccountFunding,
		FailureFeeCapUsd: e.FailureCapUSD.StringFixed(2), RequiredUsd: q.RequiredUSD.StringFixed(2),
		InsufficientUsd: q.InsufficientUSD, InsufficientToken: e.InsufficientAsset, ExpiresAt: e.ExpiresAt,
	}
	return &types.MerchantCombinedSolTokenPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: data}, nil
}
