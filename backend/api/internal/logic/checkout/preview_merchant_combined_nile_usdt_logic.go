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

type PreviewMerchantCombinedNileUsdtLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantCombinedNileUsdtLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantCombinedNileUsdtLogic {
	return &PreviewMerchantCombinedNileUsdtLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantCombinedNileUsdtLogic) PreviewMerchantCombinedNileUsdt(req *types.MerchantCombinedNilePreviewRequest) (resp *types.MerchantCombinedNileUsdtPreviewResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.PreviewCombinedNile(l.ctx, l.svcCtx.ChainAssets, a.Actor, chainassets.NileWithdrawalUSDT, req.ShareToken, req.BalanceUsd, req.WalletAddress)
	if err != nil {
		return nil, err
	}
	return &types.MerchantCombinedNileUsdtPreviewResponse{
		Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx),
		Data: types.MerchantCombinedNileUsdtPreviewData{
			AmountUsd: q.OrderUSD.StringFixed(2), BalanceUsd: q.BalanceUSD.StringFixed(2), InsufficientUsd: q.InsufficientUSD,
			Chain: nileUsdtPreviewData(q.OrderIdx, req.WalletAddress, q.ChainUSD.StringFixed(2), q.USDT),
		},
	}, nil
}
