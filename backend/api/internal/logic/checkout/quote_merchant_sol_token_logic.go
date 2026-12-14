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

type QuoteMerchantSolTokenLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewQuoteMerchantSolTokenLogic(ctx context.Context, svcCtx *svc.ServiceContext) *QuoteMerchantSolTokenLogic {
	return &QuoteMerchantSolTokenLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *QuoteMerchantSolTokenLogic) QuoteMerchantSolToken(req *types.MerchantSolTokenQuoteRequest) (resp *types.MerchantSolTokenQuoteResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if _, ok := chainassets.SolanaTokenMint(req.AssetId); !ok {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	q, err := s.QuoteSol(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.WalletAddress, req.AssetId, req.SupportsSolGasReserve)
	if err != nil {
		return nil, err
	}
	return merchantSolTokenQuoteReply(l.ctx, q)
}

func merchantSolTokenQuoteReply(ctx context.Context, q chainassets.DepositPreview) (*types.MerchantSolTokenQuoteResponse, error) {
	mint, ok := chainassets.SolanaTokenMint(q.AssetID)
	if !ok {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	payment, err := q.MerchantSolPayment()
	if err != nil {
		return nil, err
	}
	data := types.MerchantSolTokenQuoteData{
		OrderIdx: q.MerchantOrderIdx, QuoteIdx: q.QuoteIdx,
		WalletAddress: q.WalletAddress, Recipient: q.Recipient,
		FeePayer: q.FeePayer, AmountUsd: q.TargetUSD,
		UsdPerSol: q.GasUSDPerCoin, UsdPerToken: q.USDPerCoin,
		AssetId: q.AssetID, Mint: mint, PrincipalToken: payment.Principal.String(),
		FeeSol: q.MaxGas, FeeToken: payment.FeeQuantity.String(),
		TotalToken: q.PayQuantity, PlatformFundingSol: q.AccountFunding,
		MessageBase64: q.SolMessage, MessageSha256: q.MessageSHA256,
		ExpiresAt: q.ExpiresAt,
	}
	data.SolFailureFeeCapUsd = q.SolFailureFeeCapUSD
	if q.FeeFundingPending {
		data.FeeFundingPending = true
		data.QuoteIdx, data.MessageBase64, data.MessageSha256 = "", "", ""
	}
	return &types.MerchantSolTokenQuoteResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: data}, nil
}
