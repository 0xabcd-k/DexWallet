// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type PreviewMerchantCombinedTonLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantCombinedTonLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantCombinedTonLogic {
	return &PreviewMerchantCombinedTonLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantCombinedTonLogic) PreviewMerchantCombinedTon(req *types.MerchantCombinedTonPreviewRequest) (resp *types.MerchantCombinedTonPreviewResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.PreviewCombinedTON(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.BalanceUsd, req.WalletAddress)
	if err != nil {
		return nil, err
	}
	ton := q.Estimate
	return &types.MerchantCombinedTonPreviewResponse{
		Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx),
		Data: types.MerchantCombinedTonPreviewData{
			OrderIdx: q.OrderIdx, WalletAddress: ton.WalletAddress, AmountUsd: q.OrderUSD.StringFixed(2),
			BalanceUsd: q.BalanceUSD.StringFixed(2), ChainUsd: q.ChainUSD.StringFixed(2),
			UsdPerTon: ton.USDPerTON, PrincipalTon: ton.PrincipalTON, SimulatedGasTon: ton.SimulatedGasTON,
			GasBudgetTon: ton.GasBudgetTON, TotalTon: ton.TotalTON, FailureBudgetUsd: ton.FailureBudgetUSD,
			ChangeBudgetTon: ton.ChangeBudgetTON, ChangeBudgetUsd: ton.ChangeBudgetUSD,
			RequiredUsd: q.RequiredUSD.StringFixed(2), InsufficientUsd: q.InsufficientUSD, ExpiresAt: ton.ExpiresAt,
		},
	}, nil
}
