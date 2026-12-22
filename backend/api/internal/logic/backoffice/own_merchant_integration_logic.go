// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type OwnMerchantIntegrationLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOwnMerchantIntegrationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OwnMerchantIntegrationLogic {
	return &OwnMerchantIntegrationLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OwnMerchantIntegrationLogic) OwnMerchantIntegration() (resp *types.MerchantIntegrationResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	v, err := s.OwnMerchantIntegration(l.ctx, a.Actor)
	if err != nil {
		return nil, err
	}
	p, err := onboardingData(s, v.Profile)
	if err != nil {
		return nil, err
	}
	addresses, err := addressItems(s, v.Addresses.Versions)
	if err != nil {
		return nil, err
	}
	w := v.Webhook
	data := types.MerchantIntegrationData{
		DisplayName: p.Details.DisplayName, State: p.State, Reason: p.Reason,
		Credential: credentialData(p.MerchantIdx, v.Credential),
		Webhook: types.MerchantIntegrationWebhook{
			Available: w.Available, Version: w.Version, Endpoint: w.Endpoint, Audience: w.Audience, PublicKey: w.PublicKey, TestState: w.TestState,
		},
		CurrentVersion: v.Addresses.CurrentVersion, LatestVersion: v.Addresses.LatestVersion, Addresses: addresses,
		BalancePaymentsEnabled: v.BalancePaymentsEnabled,
	}
	if !w.TestCreatedAt.IsZero() {
		data.Webhook.TestCreatedAt = w.TestCreatedAt.UnixMilli()
	}
	return &types.MerchantIntegrationResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
