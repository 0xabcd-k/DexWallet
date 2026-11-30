// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package withdrawal

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	"github.com/zeromicro/go-zero/core/logx"
)

type BaseUsdcWithdrawalPreviewLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewBaseUsdcWithdrawalPreviewLogic(ctx context.Context, svcCtx *svc.ServiceContext) *BaseUsdcWithdrawalPreviewLogic {
	return &BaseUsdcWithdrawalPreviewLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *BaseUsdcWithdrawalPreviewLogic) BaseUsdcWithdrawalPreview(req *types.BaseEthWithdrawalPreviewRequest) (resp *types.BaseUsdcWithdrawalPreviewResponse, err error) {
	a, err := httpapi.WithdrawalAppActor(l.ctx)
	if err != nil {
		return nil, err
	}
	cfg := l.svcCtx.Config.Withdrawal
	if cfg == nil || (!cfg.EnableBaseUSDCPreview && !cfg.EnableBaseUSDC) {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	amount, err := cfg.BaseETHPreviewAmount(req.TotalUsd)
	if err != nil {
		return nil, err
	}
	q, err := l.svcCtx.ChainAssets.QuoteBaseUSDCWithdrawal(l.ctx, a.Actor.UserID, cfg.BaseETHPreviewTreasury, req.Recipient, amount)
	if err != nil {
		return nil, err
	}
	debit, err := wd.BaseUSDCDebitUSD(q, q.EstimatedFeeWei, wd.Completed)
	if err != nil {
		return nil, err
	}
	data := types.BaseUsdcWithdrawalPreviewData{
		Recipient: q.Recipient, TotalUsd: q.TotalUSD.StringFixed(2), NetUsdc: q.NetAtoms.Shift(-6).String(), UsdPerUsdc: q.USDPerUSDC.String(),
		EstimatedFeeEth: q.EstimatedFeeWei.Shift(-18).String(), FeeBudgetEth: q.FeeBudgetWei.Shift(-18).String(),
		EstimatedDebitUsd: debit.StringFixed(2), UsdPerEth: q.USDPerETH.String(), RateSource: q.RateSource, ExpiresAt: q.ExpiresAt.UnixMilli(),
	}
	if extra := q.FirstReceiptFeeWei.Shift(-18).Mul(q.USDPerETH); extra.IsPositive() {
		data.FirstReceiptFeeUsd = extra.String()
	}
	return &types.BaseUsdcWithdrawalPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
