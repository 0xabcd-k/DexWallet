// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package withdrawal

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/zeromicro/go-zero/core/logx"
)

type WithdrawalChannelLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewWithdrawalChannelLogic(ctx context.Context, svcCtx *svc.ServiceContext) *WithdrawalChannelLogic {
	return &WithdrawalChannelLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *WithdrawalChannelLogic) WithdrawalChannel() (resp *types.WithdrawalChannelResponse, err error) {
	if _, err := httpapi.WithdrawalAppActor(l.ctx); err != nil {
		return nil, err
	}
	d := types.WithdrawalChannelData{}
	if cfg := l.svcCtx.Config.Withdrawal; cfg != nil {
		d.TonUsdtEnabled = cfg.EnableTONUSDT
		d.TonEnabled = cfg.EnableTON
		d.TonPreviewEnabled = cfg.TONPreview != nil
		d.TonUsdtPreviewEnabled = cfg.TONPreview != nil && cfg.TONPreview.JettonFeeBudgetNano > 0
		d.Available = cfg.Treasury != ""
		d.NileUsdtEnabled = cfg.NileUSDTEnergyLimitSun > 0
		d.NileTrxEnabled = cfg.EnableNileTRX
		d.NileTrxPreviewEnabled = cfg.NileTRXPreviewTreasury != ""
		d.BaseUsdcEnabled = cfg.EnableBaseUSDC
		d.BaseUsdcPreviewEnabled = cfg.EnableBaseUSDCPreview || cfg.EnableBaseUSDC
		d.BaseEthEnabled = cfg.EnableBaseETH
		d.BaseEthPreviewEnabled = cfg.BaseETHPreviewTreasury != ""
		d.UsdcEnabled = cfg.EnableUSDC
		d.TestUsdtAssetId = cfg.TestUSDTAssetID()
		d.MinUsd = cfg.MinUSD
		d.MaxUsd = cfg.MaxUSD
	}
	return &types.WithdrawalChannelResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}
