// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/zeromicro/go-zero/core/logx"
)

type PreviewMerchantTonUsdtLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantTonUsdtLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantTonUsdtLogic {
	return &PreviewMerchantTonUsdtLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantTonUsdtLogic) PreviewMerchantTonUsdt(req *types.MerchantTonUsdtPreviewRequest) (resp *types.MerchantTonUsdtPreviewResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx.Backoffice == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := l.svcCtx.Backoffice.PreviewMerchantTONUSDT(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.WalletAddress, req.IncludeChangeEstimate, req.IncludeFeeOffer)
	if err != nil {
		return nil, err
	}
	resp = &types.MerchantTonUsdtPreviewResponse{
		Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx),
		Data: types.MerchantTonUsdtPreviewData{
			QuoteIdx: q.QuoteIdx, FailureBudgetUsd: q.FailureBudgetUSD, ChangeBudgetUsd: q.ChangeBudgetUSD, InsufficientUsd: q.InsufficientUSD,
			OrderIdx: q.OrderIdx, WalletAddress: q.WalletAddress, Master: chainassets.TONDepositTestMaster, AmountUsd: q.AmountUSD,
			UsdPerUsdt: q.USDPerUSDT, UsdPerTon: q.USDPerTON, PrincipalUsdt: q.PrincipalUSDT,
			SimulatedGasTon: q.SimulatedGasTON, GasBudgetTon: q.GasBudgetTON, WalletPaidTon: q.WalletPaidTON, PlatformReserveTon: q.PlatformReserveTON,
			FeeBudgetUsdt: q.FeeBudgetUSDT, TotalUsdt: q.TotalUSDT, ExpiresAt: q.ExpiresAt,
			ChangeNetworkTon: q.ChangeNetworkTON, ChangeNetworkUsd: q.ChangeNetworkUSD, ChangeReserveTon: q.ChangeReserveTON,
		},
	}
	if v := q.Execution; v != nil && q.QuoteIdx != "" {
		d := &resp.Data
		d.TonRecipient, d.TonUserSeqno, d.TonValidUntil = v.Recipient, int64(v.TON.UserSeqno), int64(v.TON.ValidUntil)
		d.TonAuthorizationHash, d.EmulatedMessageHash, d.RelayAttached, d.GasUsd = v.TON.AuthorizationHash, v.EmulatedMessageHash, v.RelayAttached, v.GasUSD
		d.TonJettonWalletCode = v.TON.JettonWalletCode
	}
	return resp, nil
}
