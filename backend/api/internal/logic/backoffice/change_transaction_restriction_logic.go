// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ChangeTransactionRestrictionLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewChangeTransactionRestrictionLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ChangeTransactionRestrictionLogic {
	return &ChangeTransactionRestrictionLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ChangeTransactionRestrictionLogic) ChangeTransactionRestriction(req *types.ChangeTransactionRestrictionRequest) (resp *types.TransactionRestrictionsResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	u, err := l.svcCtx.Backoffice.ChangeTransactionRestriction(l.ctx, a.Actor, req.Idx, req.Scope, req.Operation, req.Revision, req.Reason)
	if err != nil {
		return nil, err
	}
	return &types.TransactionRestrictionsResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: restrictionData(u.RestrictionRevision, u.TransactionRestrictions)}, nil
}

func restrictionData(revision, mask int64) types.TransactionRestrictions {
	return types.TransactionRestrictions{Revision: revision, Scopes: user.RestrictedScopes(mask)}
}
