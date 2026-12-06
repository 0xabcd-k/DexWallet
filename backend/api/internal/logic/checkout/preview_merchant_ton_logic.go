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

type PreviewMerchantTonLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantTonLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantTonLogic {
	return &PreviewMerchantTonLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantTonLogic) PreviewMerchantTon(req *types.MerchantTonPreviewRequest) (resp *types.MerchantTonPreviewResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.PreviewMerchantTON(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.WalletAddress, req.IncludeFeeOffer)
	if err != nil {
		return nil, err
	}
	return &types.MerchantTonPreviewResponse{
		Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx),
		Data: types.MerchantTonPreviewData{
			QuoteIdx: q.QuoteIdx, InsufficientUsd: q.InsufficientUSD, ChangeBudgetTon: q.ChangeBudgetTON, ChangeBudgetUsd: q.ChangeBudgetUSD,
			OrderIdx: q.OrderIdx, WalletAddress: q.WalletAddress, AmountUsd: q.AmountUSD, UsdPerTon: q.USDPerTON,
			PrincipalTon: q.PrincipalTON, SimulatedGasTon: q.SimulatedGasTON, GasBudgetTon: q.GasBudgetTON,
			TotalTon: q.TotalTON, FailureBudgetUsd: q.FailureBudgetUSD, ExpiresAt: q.ExpiresAt,
		},
	}, nil
}
