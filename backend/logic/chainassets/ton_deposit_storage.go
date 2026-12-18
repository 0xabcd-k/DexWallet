package chainassets

import (
	"context"
	"math/big"
	"time"

	"github.com/shopspring/decimal"
)

// Config 18 prices basechain cells and bits per 65,536 seconds. Account rent
// may advance between emulation and inclusion; use current W5 sizes and prices
// through the signed deadline for the displayed maximum, never for settlement.
type tonStorageUsed struct {
	Cells *int64 `json:"used_cells"`
	Bits  *int64 `json:"used_bits"`
}
type tonStoragePrice struct {
	Since *int64 `json:"utime_since"`
	Bit   *int64 `json:"bit_price_ps"`
	Cell  *int64 `json:"cell_price_ps"`
}

type tonDepositRent struct {
	w5, total decimal.Decimal
}

func (s *Service) tonStorageAllowance(ctx context.Context, n Network, e Endpoint, source tonW5Account, at time.Time, token *tonDepositJetton) (tonDepositRent, error) {
	prices, err := s.tonStoragePrices(ctx, n, e)
	if err != nil {
		return tonDepositRent{}, err
	}
	return tonStorageRent(prices, source, at, token)
}

func (s *Service) tonStoragePrices(ctx context.Context, n Network, e Endpoint) ([]tonStoragePrice, error) {
	var cfg struct {
		Storage struct {
			Prices []tonStoragePrice `json:"storage_prices"`
		} `json:"18"`
	}
	if err := s.request(ctx, n, e, "/v2/blockchain/config", nil, nil, &cfg); err != nil {
		return nil, err
	}
	return cfg.Storage.Prices, nil
}

func tonStorageRent(prices []tonStoragePrice, source tonW5Account, at time.Time, token *tonDepositJetton) (tonDepositRent, error) {
	end := at.Add(tonRelayValidity).Unix()
	w5, err := tonRelayStorageCost(prices, at.Unix(), end, source.storage)
	if err != nil {
		return tonDepositRent{}, err
	}
	rent := tonDepositRent{w5: w5, total: w5}
	if token != nil {
		sender, err := tonRelayStorageCost(prices, at.Unix(), end, token.senderStorage)
		if err != nil {
			return tonDepositRent{}, err
		}
		rent.total = w5.Add(sender)
	}
	return rent, nil
}

func tonRelayStorageCost(prices []tonStoragePrice, start, end int64, usage *tonStorageUsed) (decimal.Decimal, error) {
	var last int64 = -1
	var active bool
	var bit, cell int64
	for _, p := range prices {
		if p.Since == nil || p.Bit == nil || p.Cell == nil || *p.Bit < 0 || *p.Cell < 0 || *p.Since <= last {
			return decimal.Zero, invalid("invalid TON storage price schedule")
		}
		last = *p.Since
		if last <= start {
			bit, cell, active = *p.Bit, *p.Cell, true
		} else if last <= end {
			bit = max(bit, *p.Bit)
			cell = max(cell, *p.Cell)
		}
	}
	if !active || end <= start {
		return decimal.Zero, invalid("missing current TON storage prices")
	}
	if usage == nil || usage.Bits == nil || usage.Cells == nil || *usage.Bits <= 0 || *usage.Cells <= 0 {
		return decimal.Zero, invalid("missing TON account storage usage")
	}
	units := new(big.Int).Mul(big.NewInt(*usage.Bits), big.NewInt(bit))
	units.Add(units, new(big.Int).Mul(big.NewInt(*usage.Cells), big.NewInt(cell)))
	units.Mul(units, big.NewInt(end-start))
	units.Add(units, big.NewInt(65535)).Rsh(units, 16)
	return decimal.NewFromBigInt(units, -9), nil
}
