// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ChangeMerchantCredentialLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewChangeMerchantCredentialLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ChangeMerchantCredentialLogic {
	return &ChangeMerchantCredentialLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ChangeMerchantCredentialLogic) ChangeMerchantCredential(req *types.ChangeMerchantCredentialRequest) (resp *types.MerchantAPICredentialResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	row, err := s.ChangeCredential(l.ctx, a.Actor, req.MerchantIdx, req.ExpectedVersion, req.Operation, req.PublicKey, req.Reason)
	return credentialReply(l.ctx, s, row, err)
}
