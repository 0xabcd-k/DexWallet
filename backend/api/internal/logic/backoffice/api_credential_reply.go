package backoffice

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
)

func credentialData(idx string, row domain.CredentialSummary) types.MerchantAPICredentialData {
	return types.MerchantAPICredentialData{MerchantIdx: idx, Version: row.Version, State: row.State, CanManage: row.CanManage, Audience: row.Audience, Fingerprint: row.Fingerprint}
}

func credentialReply(ctx context.Context, s *domain.Service, row domain.CredentialSummary, err error) (*types.MerchantAPICredentialResponse, error) {
	if err != nil {
		return nil, err
	}
	idx, err := s.Idx(domain.MerchantProfile, row.MerchantID)
	if err != nil {
		return nil, err
	}
	data := credentialData(idx, row)
	return &types.MerchantAPICredentialResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: data}, nil
}
