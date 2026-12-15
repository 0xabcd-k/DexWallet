// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/zeromicro/go-zero/core/logx"
)

type PreviewMerchantNileTrxLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantNileTrxLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantNileTrxLogic {
	return &PreviewMerchantNileTrxLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantNileTrxLogic) PreviewMerchantNileTrx(req *types.MerchantNileTrxPreviewRequest) (resp *types.MerchantNileTrxPreviewResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	row, q, err := s.PreviewMerchantNileTRX(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.WalletAddress)
	if err != nil {
		return nil, err
	}
	idx, err := s.Idx(backoffice.OrderRealm, row.Id)
	if err != nil {
		return nil, err
	}
	return &types.MerchantNileTrxPreviewResponse{
		Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx),
		Data: nileTrxPreviewData(idx, req.WalletAddress, row.AmountUsd.StringFixed(2), q),
	}, nil
}

func nileTrxPreviewData(idx, wallet, usd string, q chainassets.MerchantNileTRXPreview) types.MerchantNileTrxPreviewData {
	return types.MerchantNileTrxPreviewData{
		OrderIdx: idx, WalletAddress: wallet, AmountUsd: usd,
		UsdPerTrx: q.USDPerTRX.String(), PrincipalTrx: q.PrincipalTRX.String(),
		EstimatedBurnTrx: q.EstimatedBurnTRX.String(), BurnWithoutBandwidthTrx: q.BurnWithoutBandwidthTRX.String(),
		EstimatedTotalTrx: q.EstimatedTotalTRX.String(), InsufficientBalance: q.InsufficientBalance,
		ReferenceBlock: q.ReferenceBlock, ExpiresAt: q.ExpiresAt.UnixMilli(),
	}
}
