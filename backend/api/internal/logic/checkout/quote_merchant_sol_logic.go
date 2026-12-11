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

type QuoteMerchantSolLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewQuoteMerchantSolLogic(ctx context.Context, svcCtx *svc.ServiceContext) *QuoteMerchantSolLogic {
	return &QuoteMerchantSolLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *QuoteMerchantSolLogic) QuoteMerchantSol(req *types.MerchantSolQuoteRequest) (resp *types.MerchantSolQuoteResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.QuoteSol(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.WalletAddress, chainassets.SolanaDevnetSOL, req.SupportsSolGasReserve)
	if err != nil {
		return nil, err
	}
	return merchantSOLQuoteReply(l.ctx, q)
}

func merchantSOLQuoteReply(ctx context.Context, q chainassets.DepositPreview) (*types.MerchantSolQuoteResponse, error) {
	payment, err := q.MerchantSolPayment()
	if err != nil {
		return nil, err
	}
	data := types.MerchantSolQuoteData{
		OrderIdx: q.MerchantOrderIdx, QuoteIdx: q.QuoteIdx,
		WalletAddress: q.WalletAddress, Recipient: q.Recipient,
		FeePayer: q.FeePayer, AmountUsd: q.TargetUSD,
		UsdPerSol: q.USDPerCoin, PrincipalSol: payment.Principal.String(),
		FeeSol: q.MaxGas, TotalSol: q.PayQuantity,
		MessageBase64: q.SolMessage, MessageSha256: q.MessageSHA256,
		ExpiresAt: q.ExpiresAt,
	}
	data.SolFailureFeeCapUsd = q.SolFailureFeeCapUSD
	if q.FeeFundingPending {
		data.FeeFundingPending = true
		data.QuoteIdx, data.MessageBase64, data.MessageSha256 = "", "", ""
	}
	return &types.MerchantSolQuoteResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: data}, nil
}
