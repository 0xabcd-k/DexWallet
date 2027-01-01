// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package account

import (
	"context"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	accountlogic "github.com/0xabcd-k/DexWallet/backend/logic/account"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type BusinessRecordsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewBusinessRecordsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *BusinessRecordsLogic {
	return &BusinessRecordsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *BusinessRecordsLogic) BusinessRecords(req *types.BusinessRecordsRequest) (resp *types.BusinessRecordsResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	if req.Scope == accountlogic.ChainHistory && !a.CanUseAppChain(l.ctx) {
		return nil, apperror.New(apperror.PermissionDenied, nil)
	}
	page, err := l.svcCtx.Accounts.BusinessRecords(l.ctx, a.Actor.UserID, l.svcCtx.Config.IDSecret, accountlogic.RecordRequest{
		IncludeChainPayments: a.CanUseAppChain(l.ctx),
		Scope:                req.Scope, Status: req.Status, BusinessIdx: req.BusinessIdx, Before: req.Before, Limit: req.Limit,
	})
	if err != nil {
		return nil, err
	}
	data := types.BusinessRecordsData{Items: make([]types.BusinessRecord, 0, len(page.Items)), NextCursor: page.NextCursor}
	for _, row := range page.Items {
		item := types.BusinessRecord{BusinessType: row.Source, BusinessIdx: row.OrderIdx, Status: row.Status, CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339Nano),
			AmountUsd: row.AmountUSD.StringFixed(2), Incoming: row.Incoming, AssetId: row.AssetID, QuoteIdx: row.QuoteIdx, ForOther: row.ForOther, MerchantOrderToken: row.OrderToken}
		item.CounterpartyNickname = row.CounterpartyNickname
		item.TaskTitle = row.TaskTitle
		if row.Points.IsPositive() {
			item.Points = row.Points.StringFixed(0)
		}
		data.Items = append(data.Items, item)
	}
	return &types.BusinessRecordsResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
