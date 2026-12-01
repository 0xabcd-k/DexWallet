// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/zeromicro/go-zero/core/logx"
)

type MerchantCheckoutLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMerchantCheckoutLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MerchantCheckoutLogic {
	return &MerchantCheckoutLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *MerchantCheckoutLogic) MerchantCheckout(req *types.MerchantCheckoutRequest) (resp *types.MerchantCheckoutResponse, err error) {
	if _, err := httpapi.Authorized(l.ctx); err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	row, err := s.Checkout(l.ctx, req.Code)
	if err != nil {
		return nil, err
	}
	idx, err := s.Idx(domain.OrderRealm, row.Id)
	if err != nil {
		return nil, err
	}
	data := types.MerchantCheckoutData{Idx: idx, MerchantName: row.MerchantName, Title: row.Title, AmountUsd: row.AmountUsd.StringFixed(2), Methods: strings.Split(row.Methods, ","), State: row.State, ExpiresAt: row.ExpiresAt.UnixMilli(), ShareToken: row.ShareToken}
	return &types.MerchantCheckoutResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
