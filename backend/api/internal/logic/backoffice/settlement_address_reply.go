package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
)

func addressData(s *domain.Service, row domain.SettlementAddress) (types.SettlementAddressVersion, error) {
	idx, err := s.Idx(domain.MerchantProfile, row.MerchantId)
	return types.SettlementAddressVersion{MerchantIdx: idx, Version: row.Version, Network: row.Network, AssetId: row.AssetId, Address: row.Address, State: row.State, Reason: row.DecisionReason}, err
}

func addressItems(s *domain.Service, rows []domain.SettlementAddress) ([]types.SettlementAddressVersion, error) {
	items := make([]types.SettlementAddressVersion, 0, len(rows))
	for _, row := range rows {
		v, err := addressData(s, row)
		if err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, nil
}

func addressReply(ctx context.Context, s *domain.Service, row domain.SettlementAddress, err error) (*types.SettlementAddressResponse, error) {
	if err != nil {
		return nil, err
	}
	data, err := addressData(s, row)
	if err != nil {
		return nil, err
	}
	return &types.SettlementAddressResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: data}, nil
}
