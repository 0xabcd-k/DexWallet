// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/zeromicro/go-zero/core/logx"
)

type QuoteMerchantBaseEthLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewQuoteMerchantBaseEthLogic(ctx context.Context, svcCtx *svc.ServiceContext) *QuoteMerchantBaseEthLogic {
	return &QuoteMerchantBaseEthLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *QuoteMerchantBaseEthLogic) QuoteMerchantBaseEth(req *types.MerchantSolQuoteRequest) (resp *types.MerchantBaseEthQuoteResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.QuoteBaseETH(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.WalletAddress)
	if err != nil {
		return nil, err
	}
	payment, err := q.MerchantBasePayment()
	if err != nil {
		return nil, err
	}
	auth, err := q.BaseAuthorization()
	if err != nil {
		return nil, err
	}
	data := types.MerchantBaseEthQuoteData{
		OrderIdx: q.MerchantOrderIdx, QuoteIdx: q.QuoteIdx,
		WalletAddress: q.WalletAddress, Recipient: q.Recipient,
		AmountUsd: q.TargetUSD, UsdPerEth: q.GasUSDPerCoin,
		PrincipalEth: payment.Principal.String(), FeeCapEth: q.MaxGas, TotalEth: q.PayQuantity,
		Digest: auth.Digest().Hex(), QuotedAt: q.QuotedAt, ValidBefore: q.BaseValidBefore, ExpiresAt: q.ExpiresAt,
	}
	if q.FeeFundingPending {
		data.FeeFundingPending = true
		data.QuoteIdx, data.Digest = "", ""
	}
	return &types.MerchantBaseEthQuoteResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
