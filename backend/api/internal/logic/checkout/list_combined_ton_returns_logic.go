// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListCombinedTonReturnsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListCombinedTonReturnsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListCombinedTonReturnsLogic {
	return &ListCombinedTonReturnsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListCombinedTonReturnsLogic) ListCombinedTonReturns(req *types.CombinedTonReturnsRequest) (resp *types.CombinedTonReturnsResponse, err error) {
	actor, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	service := l.svcCtx.Backoffice
	if service == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	return tonRefundList(l.ctx, service, actor.Actor.UserID, req.ShareToken)
}

func tonRefundList(ctx context.Context, s *backoffice.Service, payer int64, share string) (*types.CombinedTonReturnsResponse, error) {
	rows, err := s.CombinedTONReturns(ctx, payer, share)
	if err != nil {
		return nil, err
	}
	items := make([]types.CombinedTonReturnData, 0, len(rows))
	for _, r := range rows {
		var q chainreceipt.TONReturnTerms
		if err = json.Unmarshal([]byte(r.Snapshot), &q); err != nil {
			return nil, err
		}
		var reserve string
		if r.AmountUSDT != "" {
			reserve = strconv.FormatInt(q.ReserveCapNano, 10)
		}
		items = append(items, types.CombinedTonReturnData{
			IncomingHash: q.IncomingHash, AmountNano: r.Amount, AmountUsdt: r.AmountUSDT, ReserveCapNano: reserve,
			FundingNano: r.FundingNano, NetworkNano: r.NetworkNano, RefundAddress: q.RefundAddress,
			Responsibility: q.Responsibility, FeeQuoteIdx: r.QuoteIdx, FeeCapNano: strconv.FormatInt(q.FeeCapNano, 10),
			FeeCapUsd: q.FeeCapUSD, UsdPerTon: q.USDPerTON, ExpiresAt: r.ExpiresAt.UnixMilli(), Authorized: r.Authorized,
			UsedFailureNano: strconv.FormatInt(r.Used, 10), FailureState: r.Failure, ReceiveHash: r.ReceiveHash, ChargedUsd: r.Charged,
		})
	}
	return &types.CombinedTonReturnsResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: types.CombinedTonReturnsData{Items: items}}, nil
}
