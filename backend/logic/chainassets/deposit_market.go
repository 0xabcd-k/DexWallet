package chainassets

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/marketdata"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/logx"
)

type DepositMarketConfig struct {
	Source string
	MaxAge time.Duration
}

type MarketRateReader interface {
	Current(context.Context) (marketdata.Table, error)
}

type depositPrices struct {
	pay, native     decimal.Decimal
	asOf, until     time.Time
	version, source string
}

func (s *Service) currentRates(ctx context.Context) (marketdata.Table, error) {
	if s.quotes.market == nil {
		return nil, nil
	}
	rates, err := s.marketRates.Current(ctx)
	if err != nil {
		return nil, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("read USD exchange rates: %w", err))
	}
	return rates, nil
}

// A holding needs only its own price, never a gas quote. A missing observation
// must not hide an independently verified quantity or another token's value.
func (s *Service) addReferenceValues(ctx context.Context, network Network, items []Balance) {
	if s.quotes.market == nil && (!network.Testnet || len(s.quotes.assets) == 0) {
		return
	}
	rates, err := s.currentRates(ctx)
	if err != nil {
		logx.WithContext(ctx).Errorf("chain asset reference prices unavailable: %v", err)
		return
	}
	now := time.Now()
	for i, item := range items {
		if item.Status != StatusOK {
			continue
		}
		price, _, ok := s.referencePrice(network, network.Assets[i], rates, now)
		if ok {
			items[i].ReferenceUSD = decimal.RequireFromString(item.Quantity).Mul(price).String()
		}
	}
}

// An indicative value needs the asset price only. A deposit preview also
// requires a current price for the asset that pays the network fee.
func (s *Service) referencePrice(network Network, asset Asset, rates marketdata.Table, now time.Time) (decimal.Decimal, time.Time, bool) {
	if s.quotes.market == nil {
		p, ok := s.quotes.prices(asset.ID, nil, now)
		return p.pay, p.until, network.Testnet && ok
	}
	if _, configured := s.quotes.assets[asset.ID]; network.Testnet && !configured {
		return decimal.Zero, time.Time{}, false
	}
	rate, ok := rates[asset.Symbol]
	until := rate.ObservedAt().Add(s.quotes.market.MaxAge)
	return rate.USDPerCoin, until, ok && rate.USDPerCoin.IsPositive() && !rate.ObservedAt().After(now) && now.Before(until)
}

type CatalogPrice struct {
	ReferenceUnitUSD, ReferenceValidUntil string
	DepositPreview                        bool
}

// CatalogPrices reads the observation table once, including for mainnet assets
// which have no deposit channel. An unavailable feed must not hide the catalog.
func (s *Service) CatalogPrices(ctx context.Context, now time.Time) (map[string]CatalogPrice, error) {
	rates, err := s.currentRates(ctx)
	if err != nil {
		return nil, err
	}
	prices := make(map[string]CatalogPrice)
	for _, n := range s.networks {
		for _, a := range n.Assets {
			_, active := s.quotes.prices(a.ID, rates, now)
			item := CatalogPrice{DepositPreview: active}
			if price, until, ok := s.referencePrice(n, a, rates, now); ok {
				item.ReferenceUnitUSD = price.String()
				item.ReferenceValidUntil = until.UTC().Format(time.RFC3339Nano)
			}
			prices[a.ID] = item
		}
	}
	return prices, nil
}

func (b *depositBook) prices(id string, table marketdata.Table, now time.Time) (depositPrices, bool) {
	entry, ok := b.assets[id]
	if !ok {
		return depositPrices{}, false
	}
	if b.market == nil {
		p := depositPrices{pay: entry.rate, native: b.assets[entry.native.ID].rate, asOf: time.Unix(b.asOf, 0), until: time.Unix(b.until, 0), version: b.version, source: testSheetSource}
		return p, b.asOf <= now.Unix() && now.Unix() < b.until
	}
	pay, payOK := table[entry.asset.Symbol]
	gas, gasOK := table[entry.native.Symbol]
	if !payOK || !gasOK || pay.ObservedAt().After(now) || gas.ObservedAt().After(now) {
		return depositPrices{}, false
	}
	// The older of the two trades limits how long this conversion is usable.
	asOf := time.UnixMicro(min(pay.ObservedMicros, gas.ObservedMicros))
	until := asOf.Add(b.market.MaxAge)
	if now.UnixMilli() >= until.UnixMilli() {
		return depositPrices{}, false
	}
	hash := sha256.New()
	fmt.Fprintf(hash, "%q/%q/%s/%d", b.version, id, entry.gas, b.market.MaxAge)
	for _, rate := range []marketdata.Rate{pay, gas} {
		fmt.Fprintf(hash, "/%q/%s/%d", rate.TradeID, rate.USDPerCoin, rate.ObservedMicros)
	}
	version := fmt.Sprintf("%s-%x", b.market.Source, hash.Sum(nil)[:16])
	return depositPrices{pay: pay.USDPerCoin, native: gas.USDPerCoin, asOf: asOf, until: until, version: version, source: b.market.Source}, true
}

const (
	RateCurrent     = "current"
	RateUnavailable = "unavailable"
	RateUnknown     = "unknown"
	NoRateSource    = "none"
)

// QuoteHealth only reports configured prices. Keep the configured asset
// list on a read failure so a missing observation never looks disabled.
func (s *Service) QuoteHealth(ctx context.Context, now time.Time) (string, map[string]string, error) {
	if len(s.quotes.assets) == 0 {
		return NoRateSource, nil, nil
	}
	source := testSheetSource
	if s.quotes.market != nil {
		source = s.quotes.market.Source
	}
	active, err := s.DepositAvailability(ctx, now)
	status := make(map[string]string, len(s.quotes.assets))
	for id := range s.quotes.assets {
		switch {
		case err != nil:
			status[id] = RateUnknown
		case active[id]:
			status[id] = RateCurrent
		default:
			status[id] = RateUnavailable
		}
	}
	return source, status, err
}

// HasDepositPreview is the single-asset availability check.
func (s *Service) HasDepositPreview(assetID string, now time.Time) bool {
	_, err := s.depositPrices(context.Background(), assetID, now)
	return err == nil
}

func (s *Service) DepositAvailability(ctx context.Context, now time.Time) (map[string]bool, error) {
	rates, err := s.currentRates(ctx)
	if err != nil {
		return nil, err
	}
	active := make(map[string]bool, len(s.quotes.assets))
	for id := range s.quotes.assets {
		_, active[id] = s.quotes.prices(id, rates, now)
	}
	return active, nil
}

func (s *Service) depositPrices(ctx context.Context, id string, now time.Time) (depositPrices, error) {
	rates, err := s.currentRates(ctx)
	if err != nil {
		return depositPrices{}, err
	}
	prices, ok := s.quotes.prices(id, rates, now)
	if !ok {
		return depositPrices{}, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("no current USD rate for %q", id))
	}
	return prices, nil
}
