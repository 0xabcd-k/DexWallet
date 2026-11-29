// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package withdrawal

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"

	"github.com/zeromicro/go-zero/core/logx"
)

type BaseEthWithdrawalPreviewLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewBaseEthWithdrawalPreviewLogic(ctx context.Context, svcCtx *svc.ServiceContext) *BaseEthWithdrawalPreviewLogic {
	return &BaseEthWithdrawalPreviewLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *BaseEthWithdrawalPreviewLogic) BaseEthWithdrawalPreview(req *types.BaseEthWithdrawalPreviewRequest) (resp *types.BaseEthWithdrawalPreviewResponse, err error) {
	a, err := httpapi.WithdrawalAppActor(l.ctx)
	if err != nil {
		return nil, err
	}
	cfg := l.svcCtx.Config.Withdrawal
	amount, err := cfg.BaseETHPreviewAmount(req.TotalUsd)
	if err != nil {
		return nil, err
	}
	q, err := l.svcCtx.ChainAssets.QuoteBaseETHWithdrawal(l.ctx, a.Actor.UserID, cfg.BaseETHPreviewTreasury, req.Recipient, amount)
	if err != nil {
		return nil, err
	}
	debit, err := wd.BaseETHDebitUSD(q, q.EstimatedFeeWei, wd.Completed)
	if err != nil {
		return nil, err
	}
	data := types.BaseEthWithdrawalPreviewData{
		Recipient: q.Recipient, TotalUsd: q.TotalUSD.StringFixed(2), NetEth: q.NetWei.Shift(-18).String(),
		EstimatedFeeEth: q.EstimatedFeeWei.Shift(-18).String(), FeeBudgetEth: q.FeeBudgetWei.Shift(-18).String(),
		EstimatedDebitUsd: debit.StringFixed(2), UsdPerEth: q.USDPerETH.String(), RateSource: q.RateSource, ExpiresAt: q.ExpiresAt.UnixMilli(),
	}
	return &types.BaseEthWithdrawalPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
