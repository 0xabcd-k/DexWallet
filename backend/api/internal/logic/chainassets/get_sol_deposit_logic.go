// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package chainassets

import (
	"context"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	chainlogic "github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/zeromicro/go-zero/core/logx"
)

type GetSolDepositLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetSolDepositLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetSolDepositLogic {
	return &GetSolDepositLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *GetSolDepositLogic) GetSolDeposit(req *types.DepositQuoteLookupRequest) (resp *types.SolDepositOrderResponse, err error) {
	auth, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx.SolDepositOrders == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	order, err := l.svcCtx.SolDepositOrders.Get(l.ctx, auth.Actor.UserID, req.QuoteIdx)
	if err != nil {
		return nil, err
	}
	return solOrderResponse(l.ctx, order, auth.CanUseAppChain(l.ctx)), nil
}

func solOrderResponse(ctx context.Context, o deposit.SolOrder, includeMessage bool) *types.SolDepositOrderResponse {
	data := types.SolDepositOrderData{BeneficiaryIdx: o.BeneficiaryIdx, AssetId: o.AssetId, ExecutionState: o.ExecutionState, TxSignature: o.TxSignature.String, ActualFeeLamports: o.ActualLamportsFee, QuoteIdx: o.QuoteIdx, OrderIdx: o.OrderIdx, State: deposit.AwaitingSignature, MessageSha256: o.MessageSha256, LastValidBlockHeight: o.LastValidHeight, QuoteExpiresAt: o.QuoteExpiresAt, ReviewAfter: o.ReviewAfter.UnixMilli()}
	if o.FailureFeeCapUsd.Valid {
		data.SolFailureFeeCapUsd = o.FailureFeeCapUsd.Decimal.StringFixed(2)
	}
	data.SolFailureFeeOutcome = o.FailureFeeOutcome
	if o.FailureFeeChargedUsd.Valid {
		data.SolFailureFeeChargedUsd = o.FailureFeeChargedUsd.Decimal.StringFixed(2)
	}
	if includeMessage {
		data.MessageBase64 = o.MessageBase64
	}
	if _, isToken := chainlogic.SolanaTokenMint(o.AssetId); isToken && (o.ExecutionState == deposit.SolFinalized || o.ExecutionState == deposit.SolFailed) {
		data.ActualFundingLamports = strconv.FormatInt(o.ActualFundingLamports, 10)
	}
	if o.CreditVoucherId.Valid {
		data.CreditedUsd = o.CreditedUsd.Decimal.StringFixed(2)
		data.CreditedAt = o.CreditedAt.Time.UnixMilli()
	}
	if o.AcceptedAt.Valid {
		data.State = deposit.Accepted
		data.AcceptedAt = o.AcceptedAt.Time.UnixMilli()
	}
	return &types.SolDepositOrderResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: data}
}
