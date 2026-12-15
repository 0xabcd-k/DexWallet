// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type PreviewMerchantCombinedTonLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantCombinedTonLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantCombinedTonLogic {
	return &PreviewMerchantCombinedTonLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantCombinedTonLogic) PreviewMerchantCombinedTon(req *types.MerchantCombinedTonPreviewRequest) (resp *types.MerchantCombinedTonPreviewResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.PreviewCombinedTON(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.BalanceUsd, req.WalletAddress, false)
	if err != nil {
		return nil, err
	}
	return combinedTONResponse(l.ctx, q)
}

func combinedTONResponse(ctx context.Context, q backoffice.CombinedTONPreview) (*types.MerchantCombinedTonPreviewResponse, error) {
	ton := q.Estimate
	resp := &types.MerchantCombinedTonPreviewResponse{
		Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx),
		Data: types.MerchantCombinedTonPreviewData{
			OrderIdx: q.OrderIdx, WalletAddress: ton.WalletAddress, AmountUsd: q.OrderUSD.StringFixed(2),
			BalanceUsd: q.BalanceUSD.StringFixed(2), ChainUsd: q.ChainUSD.StringFixed(2),
			UsdPerTon: ton.USDPerTON, PrincipalTon: ton.PrincipalTON, SimulatedGasTon: ton.SimulatedGasTON,
			GasBudgetTon: ton.GasBudgetTON, TotalTon: ton.TotalTON, FailureBudgetUsd: ton.FailureBudgetUSD,
			ChangeBudgetTon: ton.ChangeBudgetTON, ChangeBudgetUsd: ton.ChangeBudgetUSD,
			RequiredUsd: q.RequiredUSD.StringFixed(2), InsufficientUsd: q.InsufficientUSD, ExpiresAt: ton.ExpiresAt,
		},
	}
	if q.QuoteIdx != "" {
		v := ton.Execution
		d := &resp.Data
		d.QuoteIdx = q.QuoteIdx
		d.TonRecipient, d.TonUserSeqno, d.TonValidUntil = v.Recipient, int64(v.TON.UserSeqno), int64(v.TON.ValidUntil)
		d.TonAuthorizationHash, d.EmulatedMessageHash, d.RelayAttached, d.GasUsd = v.TON.AuthorizationHash, v.EmulatedMessageHash, v.RelayAttached, v.GasUSD
	}
	return resp, nil
}
