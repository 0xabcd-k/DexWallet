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

type BeneficiaryTonPaymentsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewBeneficiaryTonPaymentsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *BeneficiaryTonPaymentsLogic {
	return &BeneficiaryTonPaymentsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *BeneficiaryTonPaymentsLogic) BeneficiaryTonPayments(req *types.TonBeneficiaryPaymentsRequest) (resp *types.BeneficiaryPaymentsResponse, err error) {
	auth, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx.TonDepositOrders == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	rows, next, err := l.svcCtx.TonDepositOrders.BeneficiaryPayments(l.ctx, auth.Actor.UserID, req.Before, req.IncludeFixtures)
	if err != nil {
		return nil, err
	}
	return beneficiaryPaymentsResponse(l.ctx, rows, next), nil
}
