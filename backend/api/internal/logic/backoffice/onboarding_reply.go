package backoffice

import (
	"context"
	"encoding/json"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
)

func onboardingData(s *domain.Service, row domain.Onboarding) (types.MerchantOnboardingData, error) {
	data := types.MerchantOnboardingData{State: row.State, Revision: row.Revision, Reason: row.Reason, AccountEmail: row.AccountEmail}
	var err error
	if data.EnterpriseIdx, err = s.Idx(domain.Enterprise, row.EnterpriseID); err != nil {
		return data, err
	}
	if data.MerchantIdx, err = s.Idx(domain.MerchantProfile, row.MerchantID); err != nil {
		return data, err
	}
	err = json.Unmarshal([]byte(row.DetailsJSON), &data.Details)
	return data, err
}

func onboardingReply(ctx context.Context, s *domain.Service, row domain.Onboarding, err error) (*types.MerchantOnboardingResponse, error) {
	if err != nil {
		return nil, err
	}
	data, err := onboardingData(s, row)
	if err != nil {
		return nil, err
	}
	return &types.MerchantOnboardingResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: data}, nil
}
