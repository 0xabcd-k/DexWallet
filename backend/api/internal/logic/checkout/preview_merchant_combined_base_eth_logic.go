// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type PreviewMerchantCombinedBaseEthLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantCombinedBaseEthLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantCombinedBaseEthLogic {
	return &PreviewMerchantCombinedBaseEthLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantCombinedBaseEthLogic) PreviewMerchantCombinedBaseEth(req *types.MerchantCombinedBaseEthPreviewRequest) (resp *types.MerchantCombinedBaseEthPreviewResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.PreviewCombinedBase(l.ctx, l.svcCtx.ChainAssets, a.Actor, chainassets.BaseSepoliaETH, req.ShareToken, req.BalanceUsd, req.WalletAddress)
	if err != nil {
		return nil, err
	}
	return combinedBasePreviewReply(l.ctx, q), nil
}

func combinedBasePreviewReply(ctx context.Context, q backoffice.CombinedBasePreview) *types.MerchantCombinedBaseEthPreviewResponse {
	e := q.Estimate
	change := e.Snapshot.BaseChangeGas
	data := types.MerchantCombinedBaseEthPreviewData{
		QuoteIdx: e.Snapshot.QuoteIdx, OrderIdx: q.OrderIdx, WalletAddress: e.Snapshot.WalletAddress, AmountUsd: q.OrderUSD.StringFixed(2),
		BalanceUsd: q.BalanceUSD.StringFixed(2), ChainUsd: q.ChainUSD.StringFixed(2), UsdPerEth: e.Budgets.ETHRate.String(),
		PrincipalEth: e.Payment.Principal.String(), FeeCapEth: e.Payment.FeeCap.String(), TotalEth: e.Snapshot.PayQuantity,
		ChangeGasEstimateEth: change.EstimateETH, ChangeGasBudgetEth: change.BudgetETH,
		ChangeGasEstimateUsd: change.EstimateUSD, ChangeGasBudgetUsd: change.BudgetUSD,
		BasePaymentCapUsd: e.Budgets.PaymentUSD.StringFixed(2), BaseChangeCapUsd: e.Budgets.ChangeUSD.StringFixed(2),
		RequiredUsd: q.RequiredUSD.StringFixed(2), InsufficientUsd: q.InsufficientUSD, InsufficientEth: e.InsufficientAsset, ExpiresAt: q.ExpiresAt,
	}
	return &types.MerchantCombinedBaseEthPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: data}
}
