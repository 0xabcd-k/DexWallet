// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package withdrawal

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type TonUsdtWithdrawalPreviewLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewTonUsdtWithdrawalPreviewLogic(ctx context.Context, svcCtx *svc.ServiceContext) *TonUsdtWithdrawalPreviewLogic {
	return &TonUsdtWithdrawalPreviewLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *TonUsdtWithdrawalPreviewLogic) TonUsdtWithdrawalPreview(req *types.TonWithdrawalPreviewRequest) (resp *types.TonUsdtWithdrawalPreviewResponse, err error) {
	a, err := httpapi.WithdrawalAppActor(l.ctx)
	if err != nil {
		return nil, err
	}
	cfg := l.svcCtx.Config.Withdrawal
	if cfg == nil || cfg.TONPreview == nil || cfg.TONPreview.JettonFeeBudgetNano <= 0 {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	total, err := cfg.PreviewAmount(req.TotalUsd)
	if err != nil {
		return nil, err
	}
	if err = l.svcCtx.Accounts.CheckAvailableUSD(l.ctx, a.Actor.UserID, total); err != nil {
		return nil, err
	}
	q, err := l.svcCtx.ChainAssets.PreviewTONUSDTWithdrawal(l.ctx, a.Actor.UserID, *cfg.TONPreview, req.Recipient, req.PublicKey, total)
	if err != nil {
		return nil, err
	}
	data := types.TonUsdtWithdrawalPreviewData{
		Recipient: req.Recipient, TotalUsd: total.StringFixed(2), NetUsdt: q.NetUSDT.String(),
		NetworkFeeTon: q.NetworkFee.String(), FeeBudgetTon: q.Budget.String(),
		AccountFundingTon: q.AccountFunding.String(), AccountFundingUsd: q.AccountFunding.Mul(q.USDPerTON).String(),
		FirstReceipt: q.FirstReceipt, EstimatedDebitUsd: q.DebitUSD.StringFixed(2),
		UsdPerTon: q.USDPerTON.String(), UsdPerUsdt: q.USDPerUSDT.String(),
		RateSource: q.RateSource, ExpiresAt: q.ExpiresAt.UnixMilli(),
	}

	return &types.TonUsdtWithdrawalPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
