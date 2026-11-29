// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package chainassets

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type BeneficiaryBasePaymentsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewBeneficiaryBasePaymentsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *BeneficiaryBasePaymentsLogic {
	return &BeneficiaryBasePaymentsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *BeneficiaryBasePaymentsLogic) BeneficiaryBasePayments(req *types.BaseBeneficiaryPaymentsRequest) (resp *types.BeneficiaryPaymentsResponse, err error) {
	auth, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx.BaseDepositOrders == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	rows, next, err := l.svcCtx.BaseDepositOrders.BeneficiaryPayments(l.ctx, auth.Actor.UserID, req.Before, req.IncludeNative)
	if err != nil {
		return nil, err
	}
	return beneficiaryPaymentsResponse(l.ctx, rows, next), nil
}
