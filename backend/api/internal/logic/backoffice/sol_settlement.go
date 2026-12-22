package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

func settlementData(s *domain.Service, r domain.SolSettlement) (v types.SolSettlementData, err error) {
	v.SettlementIdx, err = s.Idx(domain.SolSettlementRealm, r.Id)
	if err != nil {
		return v, err
	}
	v.MerchantIdx, err = s.Idx(domain.MerchantProfile, r.MerchantId)
	if err != nil {
		return v, err
	}
	v.QuoteIdx, err = s.Idx(domain.SolSettlementQuoteRealm, r.AcceptedQuoteId.Int64)
	if err != nil {
		return v, err
	}
	v.ReviewEnabled = s.SettlementReviewEnabled(r.AssetId)
	if r.AcceptedQuoteId.Valid || (v.ReviewEnabled && r.State == domain.SettlementQuoted) {
		v.FeePolicy = domain.SettlementPolicy(r.AssetId)
	}
	if r.RequestedAt.Valid {
		v.RequestedAt = r.RequestedAt.Time.UnixMilli()
	}
	v.PayoutSignature, v.ChargedUsd = r.PayoutSignature, r.ChargedUsd.StringFixed(2)
	if r.ClosedAt.Valid {
		v.ClosedAt = r.ClosedAt.Time.UnixMilli()
	}
	v.State, v.AddressVersion, v.Network, v.AssetId, v.Address = r.State, r.AddressVersion, r.Network, r.AssetId, r.Recipient
	v.AmountUsd = r.AmountUsd.StringFixed(2)
	if chainassets.IsTONWithdrawalAsset(r.AssetId) {
		ton := func(n int64) string { return decimal.New(n, -9).String() }
		v.UsdPerTon, v.FeeCapTon, v.EstimatedFeeTon = r.UsdPerTon, ton(r.FeeCapNano), ton(r.EstimatedFeeNano)
		v.NetworkFeeTon, v.UsedFeeTon, v.PlatformStorageTon = ton(r.NetworkFeeNano), ton(r.UsedFeeNano), ton(r.PlatformStorageNano)
		if r.RequestedAt.Valid {
			v.RequestFeeTon = ton(r.RequestFeeNano)
		}
		if r.AssetId == chainassets.TONDepositTestUSDT {
			v.UsdPerTestUsdt, v.NetTestUsdt = r.UsdPerToken, decimal.New(r.NetTokenAtoms, -6).String()
			v.EstimatedFundingTon = ton(r.EstimatedFundingNano)
			if r.State == domain.SettlementSettled {
				v.ActualFundingTon = ton(r.ActualFundingNano)
			}
		} else {
			v.SentTon, v.EstimatedGainTon, v.RecipientFeeTon = ton(r.SentNano), ton(r.EstimatedGainNano), ton(r.SentNano-r.EstimatedGainNano)
			if r.State == domain.SettlementSettled {
				v.ActualGainTon = ton(r.ActualGainNano)
			}
		}
	} else if chainassets.IsNileWithdrawalAsset(r.AssetId) {
		trx := func(sun int64) string { return decimal.New(sun, -6).String() }
		v.UsdPerTrx, v.FeeCapTrx = r.UsdPerTrx, trx(r.FeeCapSun)
		if r.AssetId == chainassets.NileWithdrawalUSDT {
			v.UsdPerTestUsdt, v.NetTestUsdt = r.UsdPerToken, decimal.New(r.NetTokenAtoms, -6).String()
			v.EnergyLimitTrx, v.EstimatedEnergyTrx = trx(r.EnergyLimitSun), trx(r.EstimatedEnergySun)
			v.EstimatedBandwidthTrx = trx(r.EstimatedFeeSun - r.EstimatedEnergySun)
		} else {
			v.NetTrx = trx(r.NetSun)
		}
		v.EstimatedFeeTrx, v.NetworkFeeTrx, v.UsedFeeTrx = trx(r.EstimatedFeeSun), trx(r.NetworkFeeSun), trx(r.UsedFeeSun)
		if r.FirstReceiptFeeSun > 0 {
			v.FirstReceiptFeeTrx = trx(r.FirstReceiptFeeSun)
		}
		if r.RequestedAt.Valid {
			v.RequestFeeTrx = trx(r.RequestFeeSun)
		}
	} else if chainassets.IsBaseWithdrawalAsset(r.AssetId) {
		v.UsdPerEth = r.UsdPerEth
		if r.AssetId == chainassets.BaseSepoliaETH {
			v.NetEth = r.NetWei.Shift(-18).String()
		} else {
			v.NetUsdc, v.UsdPerUsdc = decimal.New(r.NetTokenAtoms, -6).String(), r.UsdPerToken
			if r.FirstReceiptFeeWei.IsPositive() {
				v.FirstReceiptFeeEth = r.FirstReceiptFeeWei.Shift(-18).String()
			}
		}
		v.FeeCapEth = r.FeeCapWei.Shift(-18).String()
		v.UsedFeeEth = r.UsedFeeWei.Shift(-18).String()
		v.NetworkFeeEth = r.NetworkFeeWei.Shift(-18).String()
		if r.RequestedAt.Valid {
			v.RequestFeeEth = r.RequestFeeWei.Shift(-18).String()
		}
	} else {
		v.UsdPerSol = r.UsdPerSol
		if r.RequestedAt.Valid {
			v.RequestFeeSol = decimal.New(r.RequestFeeLamports, -9).String()
		}
		v.NetworkFeeSol = decimal.New(r.NetworkFeeLamports, -9).String()
		v.UsedFeeSol = decimal.New(r.UsedFeeLamports, -9).String()
		v.FeeCapSol = decimal.New(r.FeeCapLamports, -9).String()
		if r.NetTokenAtoms > 0 {
			net := decimal.New(r.NetTokenAtoms, -6).String()
			if domain.SettlementPolicy(r.AssetId) == domain.TestUSDTSettlementGasPolicy {
				v.NetTestUsdt, v.UsdPerTestUsdt = net, r.UsdPerToken
			} else {
				v.NetUsdc, v.UsdPerUsdc = net, r.UsdPerToken
			}
			v.FundingCapSol = decimal.New(r.FundingCapLamports, -9).String()
			v.FundedSol = decimal.New(r.FundedLamports, -9).String()
		} else {
			v.NetSol = decimal.New(r.NetLamports, -9).String()
		}
	}
	v.ExpiresAt, v.ReviewReason = r.ExpiresAt.UnixMilli(), r.ReviewReason
	if r.SubmittedAt.Valid {
		v.SubmittedAt = r.SubmittedAt.Time.UnixMilli()
	}
	return v, nil
}

func settlementReply(ctx context.Context, s *domain.Service, r domain.SolSettlement) (*types.SolSettlementResponse, error) {
	v, err := settlementData(s, r)
	if err != nil {
		return nil, err
	}
	return &types.SolSettlementResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: v}, nil
}

func settlementListReply(ctx context.Context, s *domain.Service, rows []domain.SolSettlement) (*types.SolSettlementListResponse, error) {
	items := make([]types.SolSettlementData, 0, len(rows))
	for _, r := range rows {
		v, err := settlementData(s, r)
		if err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return &types.SolSettlementListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: types.SolSettlementListData{Items: items}}, nil
}
