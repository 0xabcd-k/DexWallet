// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package withdrawal

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/zeromicro/go-zero/core/logx"
)

type TonWithdrawalPreviewLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewTonWithdrawalPreviewLogic(ctx context.Context, svcCtx *svc.ServiceContext) *TonWithdrawalPreviewLogic {
	return &TonWithdrawalPreviewLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *TonWithdrawalPreviewLogic) TonWithdrawalPreview(req *types.TonWithdrawalPreviewRequest) (resp *types.TonWithdrawalPreviewResponse, err error) {
	a, err := httpapi.WithdrawalAppActor(l.ctx)
	if err != nil {
		return nil, err
	}
	cfg := l.svcCtx.Config.Withdrawal
	if cfg == nil || cfg.TONPreview == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	total, err := cfg.PreviewAmount(req.TotalUsd)
	if err != nil {
		return nil, err
	}
	q, err := l.svcCtx.ChainAssets.PreviewTONWithdrawal(l.ctx, a.Actor.UserID, *cfg.TONPreview, req.Recipient, req.PublicKey, total)
	if err != nil {
		return nil, err
	}
	data := types.TonWithdrawalPreviewData{
		Recipient: req.Recipient, RecipientState: q.RecipientState, TotalUsd: total.StringFixed(2),
		SentTon: q.Sent.String(), EstimatedGainTon: q.EstimatedGain.String(),
		RecipientFeeTon: q.RecipientFee.String(), PlatformFeeTon: q.PlatformFee.String(), FeeBudgetTon: q.FeeBudget.String(),
		EstimatedDebitUsd: q.EstimatedDebitUSD.StringFixed(2), UsdPerTon: q.USDPerTON.String(),
		RateSource: q.RateSource, ExpiresAt: q.ExpiresAt.UnixMilli(),
	}
	return &types.TonWithdrawalPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
