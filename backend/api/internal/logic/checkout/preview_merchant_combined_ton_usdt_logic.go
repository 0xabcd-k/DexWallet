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

type PreviewMerchantCombinedTonUsdtLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantCombinedTonUsdtLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantCombinedTonUsdtLogic {
	return &PreviewMerchantCombinedTonUsdtLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantCombinedTonUsdtLogic) PreviewMerchantCombinedTonUsdt(req *types.MerchantCombinedTonPreviewRequest) (resp *types.MerchantCombinedTonUsdtPreviewResponse, err error) {
	auth, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	service := l.svcCtx.Backoffice
	if service == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	split, err := service.PreviewCombinedTONUSDT(l.ctx, l.svcCtx.ChainAssets, auth.Actor, req.ShareToken, req.BalanceUsd, req.WalletAddress, false)
	if err != nil {
		return nil, err
	}
	return combinedTONUSDTResponse(l.ctx, split)
}

func combinedTONUSDTResponse(ctx context.Context, split backoffice.CombinedTONUSDTPreview) (*types.MerchantCombinedTonUsdtPreviewResponse, error) {
	q := split.Estimate
	resp := &types.MerchantCombinedTonUsdtPreviewResponse{
		Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx),
		Data: types.MerchantCombinedTonUsdtPreviewData{
			QuoteIdx: split.QuoteIdx, OrderIdx: split.OrderIdx, WalletAddress: q.WalletAddress, Master: chainassets.TONDepositTestMaster,
			AmountUsd: split.OrderUSD.StringFixed(2), BalanceUsd: split.BalanceUSD.StringFixed(2), ChainUsd: split.ChainUSD.StringFixed(2),
			UsdPerUsdt: q.USDPerUSDT, UsdPerTon: q.USDPerTON, PrincipalUsdt: q.PrincipalUSDT,
			SimulatedGasTon: q.SimulatedGasTON, GasBudgetTon: q.GasBudgetTON, WalletPaidTon: q.WalletPaidTON, PlatformReserveTon: q.PlatformReserveTON,
			FeeBudgetUsdt: q.FeeBudgetUSDT, TotalUsdt: q.TotalUSDT, ExpiresAt: q.ExpiresAt,
			ChangeNetworkTon: q.ChangeNetworkTON, ChangeNetworkUsd: q.ChangeNetworkUSD, ChangeReserveTon: q.ChangeReserveTON,
			FailureBudgetUsd: split.FailureUSD.StringFixed(2), ChangeBudgetUsd: split.ChangeUSD.StringFixed(2),
			RequiredUsd: split.RequiredUSD.StringFixed(2), InsufficientUsd: split.InsufficientUSD,
		},
	}
	if v := q.Execution; v != nil && split.QuoteIdx != "" {
		d := &resp.Data
		d.TonRecipient, d.TonUserSeqno, d.TonValidUntil = v.Recipient, int64(v.TON.UserSeqno), int64(v.TON.ValidUntil)
		d.TonAuthorizationHash, d.EmulatedMessageHash, d.RelayAttached, d.GasUsd = v.TON.AuthorizationHash, v.EmulatedMessageHash, v.RelayAttached, v.GasUSD
		d.TonJettonWalletCode = v.TON.JettonWalletCode
	}
	return resp, nil
}
