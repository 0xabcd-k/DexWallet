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

type NileTrxWithdrawalPreviewLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewNileTrxWithdrawalPreviewLogic(ctx context.Context, svcCtx *svc.ServiceContext) *NileTrxWithdrawalPreviewLogic {
	return &NileTrxWithdrawalPreviewLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *NileTrxWithdrawalPreviewLogic) NileTrxWithdrawalPreview(req *types.BaseEthWithdrawalPreviewRequest) (resp *types.NileTrxWithdrawalPreviewResponse, err error) {
	a, err := httpapi.WithdrawalAppActor(l.ctx)
	if err != nil {
		return nil, err
	}
	cfg := l.svcCtx.Config.Withdrawal
	if cfg == nil || cfg.NileTRXPreviewTreasury == "" {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	total, err := cfg.PreviewAmount(req.TotalUsd)
	if err != nil {
		return nil, err
	}
	q, err := l.svcCtx.ChainAssets.PreviewNileTRXWithdrawal(l.ctx, a.Actor.UserID, cfg.NileTRXPreviewTreasury, req.Recipient, total)
	if err != nil {
		return nil, err
	}
	data := types.NileTrxWithdrawalPreviewData{
		Recipient: req.Recipient, TotalUsd: total.StringFixed(2), NetTrx: q.NetTRX.String(),
		EstimatedFeeTrx: q.EstimatedFeeTRX.String(), FeeBudgetTrx: q.FeeBudgetTRX.String(),
		EstimatedDebitUsd: q.EstimatedDebitUSD.StringFixed(2), UsdPerTrx: q.USDPerTRX.String(),
		RateSource: q.RateSource, ExpiresAt: q.ExpiresAt.UnixMilli(),
	}
	if extra := q.FirstReceiptFeeTRX.Mul(q.USDPerTRX); extra.IsPositive() {
		data.FirstReceiptFeeUsd = extra.String()
	}
	return &types.NileTrxWithdrawalPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
