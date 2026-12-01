// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package merchantapi

import (
	"context"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type MerchantIdentityCheckLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMerchantIdentityCheckLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MerchantIdentityCheckLogic {
	return &MerchantIdentityCheckLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *MerchantIdentityCheckLogic) MerchantIdentityCheck(req *types.MerchantIdentityCheckRequest) (resp *types.MerchantIdentityCheckResponse, err error) {
	id, err := domain.RequestMerchant(l.ctx)
	if err != nil {
		return nil, err
	}
	if len(req.Challenge) > 128 || strings.TrimSpace(req.Challenge) == "" {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	data := types.MerchantIdentityCheckData{MerchantIdx: id.MerchantIdx, MerchantState: id.State, CredentialVersion: id.Version, Challenge: req.Challenge}
	return &types.MerchantIdentityCheckResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
