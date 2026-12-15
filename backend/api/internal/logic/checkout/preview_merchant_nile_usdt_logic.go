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
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/logx"
)

type PreviewMerchantNileUsdtLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantNileUsdtLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantNileUsdtLogic {
	return &PreviewMerchantNileUsdtLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantNileUsdtLogic) PreviewMerchantNileUsdt(req *types.MerchantNileTrxPreviewRequest) (resp *types.MerchantNileUsdtPreviewResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	row, q, err := s.PreviewMerchantNileUSDT(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.WalletAddress)
	if err != nil {
		return nil, err
	}
	idx, err := s.Idx(backoffice.OrderRealm, row.Id)
	if err != nil {
		return nil, err
	}
	return &types.MerchantNileUsdtPreviewResponse{
		Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx),
		Data: nileUsdtPreviewData(idx, req.WalletAddress, row.AmountUsd.StringFixed(2), q),
	}, nil
}

func nileUsdtPreviewData(idx, wallet, usd string, q chainassets.MerchantNileUSDTPreview) types.MerchantNileUsdtPreviewData {
	cost := q.Cost
	trx := func(sun int64) string { return decimal.New(sun, -6).String() }
	return types.MerchantNileUsdtPreviewData{
		OrderIdx: idx, WalletAddress: wallet, AmountUsd: usd, Contract: cost.Contract,
		PrincipalUsdt: q.PrincipalUSDT.String(), UsdPerUsdt: q.USDPerUSDT.String(), UsdPerTrx: q.USDPerTRX.String(),
		EnergyBurnTrx: trx(cost.ExpectedEnergyBurnSun), BandwidthBurnTrx: trx(cost.ExpectedBandwidthBurnSun),
		EstimatedBurnTrx: trx(cost.ExpectedBurnSun), EnergyLimitTrx: trx(cost.EnergyFeeLimitSun),
		BurnWithoutBandwidthTrx: trx(cost.BandwidthFullBurnSun), InsufficientTrx: cost.ExpectedBurnSun > cost.TreasuryBalanceSun,
		ReferenceBlock: cost.Reference.Height, ExpiresAt: q.ExpiresAt.UnixMilli(),
	}
}
