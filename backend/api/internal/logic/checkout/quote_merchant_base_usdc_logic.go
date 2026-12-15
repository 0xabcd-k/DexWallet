// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/zeromicro/go-zero/core/logx"
)

type QuoteMerchantBaseUsdcLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewQuoteMerchantBaseUsdcLogic(ctx context.Context, svcCtx *svc.ServiceContext) *QuoteMerchantBaseUsdcLogic {
	return &QuoteMerchantBaseUsdcLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *QuoteMerchantBaseUsdcLogic) QuoteMerchantBaseUsdc(req *types.MerchantSolQuoteRequest) (resp *types.MerchantBaseUsdcQuoteResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.QuoteBaseUSDC(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.WalletAddress, req.SupportsBaseGasReserve)
	if err != nil {
		return nil, err
	}
	return merchantBaseUSDCSigningReply(l.ctx, q)
}

func merchantBaseUSDCSigningReply(ctx context.Context, q chainassets.DepositPreview) (*types.MerchantBaseUsdcQuoteResponse, error) {
	payment, err := q.MerchantBasePayment()
	if err != nil {
		return nil, err
	}
	auth, err := q.BaseAuthorization()
	if err != nil {
		return nil, err
	}
	data := types.MerchantBaseUsdcQuoteData{OrderIdx: q.MerchantOrderIdx, QuoteIdx: q.QuoteIdx, WalletAddress: q.WalletAddress, Recipient: q.Recipient, AmountUsd: q.TargetUSD, UsdPerEth: q.GasUSDPerCoin, UsdPerUsdc: q.USDPerCoin, PrincipalUsdc: payment.Principal.String(), FeeCapUsdc: payment.FeeCap.String(), FeeCapEth: q.MaxGas, TotalUsdc: q.PayQuantity, Digest: auth.Digest().Hex(), ValidBefore: q.BaseValidBefore, ExpiresAt: q.ExpiresAt}
	data.BasePaymentCapUsd, data.BaseChangeCapUsd = q.BasePaymentCapUSD, q.BaseChangeCapUSD
	if fee := q.BaseChangeGas; fee != nil {
		data.ChangeGasEstimateEth, data.ChangeGasBudgetEth = fee.EstimateETH, fee.BudgetETH
		data.ChangeGasEstimateUsd, data.ChangeGasBudgetUsd = fee.EstimateUSD, fee.BudgetUSD
	}
	if q.FeeFundingPending {
		data.FeeFundingPending = true
		data.QuoteIdx, data.Digest = "", ""
	}
	return &types.MerchantBaseUsdcQuoteResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: data}, nil
}
