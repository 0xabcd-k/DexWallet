package chainassets

import (
	"context"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/shopspring/decimal"
)

// NileUSDTTransferCost describes network burn for a simulated single-signer
// transfer at the sampled prices. The signed fee_limit only bounds Energy.
type NileUSDTTransferCost struct {
	FirstReceiptBurnSun                                              int64
	Reference                                                        tronnative.Head
	Contract, Sender, Recipient, TokenAtoms, RecipientBalanceAtoms   string
	TreasuryBalanceSun                                               int64
	Energy, AvailableEnergy, SunPerEnergy                            int64
	Bandwidth, StakedBandwidth, FreeBandwidth, SunPerBandwidth       int64
	ExpectedEnergyBurnSun, ExpectedBandwidthBurnSun, ExpectedBurnSun int64
	EnergyFeeLimitSun, BandwidthFullBurnSun, BurnBudgetSun           int64
}

func (c *NileUSDTTransferCost) price(usage nileEnergyEstimate, r nileTreasuryResources) error {
	if r.EnergyLimit < 0 || r.EnergyUsed < 0 || usage.SunPerBandwidth <= 0 || c.Bandwidth > math.MaxInt64/usage.SunPerBandwidth {
		return nileEstimateUnavailable("invalid Nile resources or bandwidth tariff")
	}
	c.Energy, c.SunPerEnergy, c.SunPerBandwidth = usage.Energy, usage.SunPerEnergy, usage.SunPerBandwidth
	c.AvailableEnergy = max(0, r.EnergyLimit-r.EnergyUsed)
	c.StakedBandwidth, c.FreeBandwidth = max(0, r.NetLimit-r.NetUsed), max(0, *r.FreeNetLimit-r.FreeNetUsed)
	c.BandwidthFullBurnSun = c.Bandwidth * c.SunPerBandwidth
	if c.EnergyFeeLimitSun > math.MaxInt64-c.BandwidthFullBurnSun {
		return nileEstimateUnavailable("Nile USDT fee budget overflows sun")
	}
	c.BurnBudgetSun = c.EnergyFeeLimitSun + c.BandwidthFullBurnSun
	// priceNileEnergy checked that the entire simulation fits the Energy cap.
	c.ExpectedEnergyBurnSun = max(0, c.Energy-c.AvailableEnergy) * c.SunPerEnergy
	c.ExpectedBandwidthBurnSun = nileBandwidthBurn(c.Bandwidth, c.BandwidthFullBurnSun, c.StakedBandwidth, c.FreeBandwidth)
	c.ExpectedBurnSun = c.ExpectedEnergyBurnSun + c.ExpectedBandwidthBurnSun
	return nil
}

// NileUSDTWithdrawalCost only simulates the verified project token. It has no
// order, ledger, private key or broadcast dependency.
func (s *Service) NileUSDTWithdrawalCost(ctx context.Context, sender, recipient, atoms string, feeLimitSun int64) (NileUSDTTransferCost, error) {
	return s.nileUSDTTransferCost(ctx, sender, recipient, atoms, feeLimitSun, nil, nileWithdrawal)
}

type nileWithdrawalSpend struct {
	total  decimal.Decimal
	prices depositPrices
}

type nileCostPurpose int

const (
	nileWithdrawal nileCostPurpose = iota
	nileMerchantPayment
)

func (s *Service) nileUSDTTransferCost(ctx context.Context, sender, recipient, atoms string, feeLimitSun int64, spend *nileWithdrawalSpend, purpose nileCostPurpose) (NileUSDTTransferCost, error) {
	var empty NileUSDTTransferCost
	if s.NileUSDTContract() != NileDepositUSDTContract {
		return empty, nileEstimateUnavailable("configure the verified Nile test USDT contract")
	}
	from, err := tronnative.AddressBytes(sender)
	if err != nil || sender == recipient || feeLimitSun <= 0 {
		return empty, badTarget("expected a Nile sender, a distinct payee and a positive Energy fee limit")
	}
	to, err := tronnative.AddressBytes(recipient)
	if err != nil {
		return empty, badTarget("invalid Nile recipient")
	}
	if _, err = tronnative.TransferData(recipient, atoms); err != nil {
		return empty, badTarget("invalid Nile USDT amount")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	n, e, err := s.nileFull(ctx)
	if err != nil {
		return empty, apperror.New(apperror.ServiceUnavailable, err)
	}
	head, err := s.nileDepositHead(ctx, n, e)
	if err != nil {
		return empty, err
	}
	read := s.nileQuoteReader(ctx, n, e)
	fromHex, toHex := hex.EncodeToString(from), hex.EncodeToString(to)
	treasury, err := readNileTreasury(read, fromHex)
	if err != nil {
		return empty, err
	}
	_, err = nileWithdrawalRecipientActive(read, toHex)
	if err != nil {
		return empty, err
	}

	tx := tronnative.Transfer{
		Sender: sender, Recipient: recipient, Reference: head, Expiration: head.Timestamp + tronnative.Lifetime.Milliseconds(),
		TokenContract: NileDepositUSDTContract, TokenAtoms: atoms, FeeLimitSun: feeLimitSun,
	}
	raw, err := tx.Raw()
	if err != nil {
		return empty, err
	}
	// ABI transfer amounts always occupy 32 bytes. Price the template size first,
	// then simulate the exact net amount that fits the user's dollar limit.
	var quotedBudget int64
	if spend != nil {
		rates, err := priceNileEnergy(read, 0, feeLimitSun)
		if err != nil {
			return empty, err
		}
		bw := int64(tronnative.SingleSignatureBandwidth(raw))
		if rates.SunPerBandwidth <= 0 || bw > (math.MaxInt64-feeLimitSun)/rates.SunPerBandwidth {
			return empty, nileEstimateUnavailable("invalid Nile bandwidth budget")
		}
		quotedBudget = feeLimitSun + bw*rates.SunPerBandwidth
		remaining := spend.total.Sub(decimal.New(quotedBudget, -6).Mul(spend.prices.native))
		net, _ := remaining.Shift(6).QuoRem(spend.prices.pay, 0)
		if !net.IsPositive() {
			return empty, apperror.New(apperror.WithdrawalBudgetTooLow, errors.New("network budget exceeds withdrawal"))
		}
		tx.TokenAtoms = net.String()
		if _, err = tronnative.TransferData(recipient, tx.TokenAtoms); err != nil {
			return empty, badTarget("unsupported Nile token amount")
		}
	}
	usage, err := estimateNileTokenEnergy(read, fromHex, toHex, tx)
	var ae *apperror.Error
	if purpose == nileWithdrawal && errors.As(err, &ae) && ae.Code == apperror.InsufficientBalance {
		return empty, nileEstimateUnavailable("insufficient treasury test USDT")
	}
	if err != nil {
		return empty, err
	}
	resources, err := readNileTreasuryResources(read, fromHex)
	if err != nil {
		return empty, err
	}
	c := NileUSDTTransferCost{
		Reference: head, Contract: tx.TokenContract, Sender: sender, Recipient: recipient,
		TokenAtoms: tx.TokenAtoms, TreasuryBalanceSun: treasury.Balance,
		Bandwidth: int64(tronnative.SingleSignatureBandwidth(raw)), EnergyFeeLimitSun: feeLimitSun,
	}
	if err = c.price(usage, resources); err != nil {
		return empty, err
	}
	if purpose == nileWithdrawal {
		if err := c.checkFirstReceiptBurn(read, fromHex, toHex, tx); err != nil {
			return empty, err
		}
	}
	if spend != nil && c.BurnBudgetSun != quotedBudget {
		return empty, nileEstimateUnavailable("Nile fee tariff changed during quote")
	}
	if time.Now().UnixMilli() >= head.Timestamp+depositPreviewTTL.Milliseconds() {
		return empty, nileEstimateUnavailable("Nile USDT cost snapshot expired")
	}
	return c, nil
}

// Withdrawals disclose the incremental cost of a first receipt before authorization.
func (c *NileUSDTTransferCost) checkFirstReceiptBurn(read nileQuoteRead, fromHex, toHex string, tx tronnative.Transfer) error {
	token, _ := tronnative.AddressBytes(tx.TokenContract)
	balanceCall := nileTriggerValue{Owner: fromHex, Contract: hex.EncodeToString(token), Data: balanceOfSelector + strings.Repeat("0", 24) + toHex[2:]}
	_, balance, err := balanceCall.simulate(read)
	if err != nil {
		return err
	}
	c.RecipientBalanceAtoms = balance.String()
	if balance.Sign() == 0 && c.ExpectedEnergyBurnSun > 0 {
		// The reference is an existing holder of this exact Nile test contract.
		// Only the actual payee can enter the signed transaction.
		var compared bool
		for _, wallet := range []string{"TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio", "TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH"} {
			if wallet == tx.Recipient || wallet == tx.Sender {
				continue
			}
			ctrl, _ := tronnative.AddressBytes(wallet)
			ctrlHex := hex.EncodeToString(ctrl)
			balanceCall.Data = balanceOfSelector + strings.Repeat("0", 24) + ctrlHex[2:]
			_, held, err := balanceCall.simulate(read)
			if err != nil {
				return err
			}
			if held.Sign() == 0 {
				continue
			}
			reference := tx
			reference.Recipient = wallet
			baseline, err := estimateNileTokenEnergy(read, fromHex, ctrlHex, reference)
			if err != nil {
				return err
			}
			burn := max(0, baseline.Energy-c.AvailableEnergy) * c.SunPerEnergy
			c.FirstReceiptBurnSun = max(0, c.ExpectedEnergyBurnSun-burn)
			compared = true
			break
		}
		if !compared {
			return nileEstimateUnavailable("no funded comparison holder for the Nile test token")
		}
	}
	return nil
}

var errNileEnergyLimit = errors.New("Nile fee limit cannot cover simulated Energy at current chain parameters")

func IsNileWithdrawalAsset(asset string) bool {
	return asset == TRONNileTRX || asset == NileWithdrawalUSDT
}

func (s *Service) QuoteNileUSDTWithdrawal(ctx context.Context, user int64, sender, recipient string, total decimal.Decimal, limit int64) (WithdrawalTerms, error) {
	var empty WithdrawalTerms
	if s.limiter == nil {
		return empty, nileEstimateUnavailable("withdrawal quote limiter missing")
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return empty, err
	}
	prices, err := s.depositPrices(ctx, NileWithdrawalUSDT, time.Now())
	if err != nil {
		return empty, err
	}
	c, err := s.nileUSDTTransferCost(ctx, sender, recipient, "1", limit, &nileWithdrawalSpend{total, prices}, nileWithdrawal)
	if err != nil {
		return empty, err
	}
	until := nileUSDTExpiry(c, prices)
	if !time.Now().Before(until) || c.TreasuryBalanceSun < c.BurnBudgetSun {
		return empty, nileEstimateUnavailable("expired quote or insufficient treasury TRX")
	}
	return WithdrawalTerms{FirstReceiptFeeAtoms: decimal.NewFromInt(c.FirstReceiptBurnSun), Rate: prices.pay, GasRate: prices.native, NetAtoms: decimal.RequireFromString(c.TokenAtoms), FeeAtoms: decimal.NewFromInt(c.BurnBudgetSun), EstimatedFeeAtoms: decimal.NewFromInt(c.ExpectedBurnSun), EstimatedEnergySun: c.ExpectedEnergyBurnSun, RateVersion: prices.version, RateSource: prices.source, ExpiresAt: until}, nil
}

func nileUSDTExpiry(c NileUSDTTransferCost, p depositPrices) time.Time {
	until := time.UnixMilli(c.Reference.Timestamp).Add(depositPreviewTTL)
	if p.until.Before(until) {
		return p.until
	}
	return until
}

func (s *Service) CheckNileUSDTWithdrawal(ctx context.Context, sender, recipient string, original WithdrawalTerms, limit int64) (tronnative.Transfer, time.Time, error) {
	var empty tronnative.Transfer
	prices, err := s.depositPrices(ctx, NileWithdrawalUSDT, time.Now())
	if err != nil {
		return empty, time.Time{}, err
	}
	if prices.source != original.RateSource || !prices.pay.Equal(original.Rate) || !prices.native.Equal(original.GasRate) {
		return empty, time.Time{}, ErrNileWithdrawalTermsChanged
	}
	plan, err := s.CheckNileUSDTTransfer(ctx, sender, recipient, original.NetAtoms.String(), original.FeeAtoms, limit, original.FirstReceiptFeeAtoms.IsPositive())
	if err != nil {
		return empty, time.Time{}, err
	}
	if prices.until.Before(plan.ExpiresAt) {
		plan.ExpiresAt = prices.until
	}
	return plan.Transfer, plan.ExpiresAt, nil
}

// CheckNileUSDTTransfer uses the exact token amount and signed Energy limit.
// The full bandwidth burn must also fit the remaining authorization.
func (s *Service) CheckNileUSDTTransfer(ctx context.Context, sender, recipient, atoms string, budget decimal.Decimal, limit int64, extraAuthorized bool) (NileTransferPlan, error) {
	c, err := s.NileUSDTWithdrawalCost(ctx, sender, recipient, atoms, limit)
	if errors.Is(err, errNileEnergyLimit) || errors.Is(err, errNileRecipientType) {
		return NileTransferPlan{}, ErrNileWithdrawalTermsChanged
	}
	if err != nil {
		return NileTransferPlan{}, err
	}
	if (c.FirstReceiptBurnSun > 0 && !extraAuthorized) || decimal.NewFromInt(c.BurnBudgetSun).GreaterThan(budget) {
		return NileTransferPlan{}, ErrNileWithdrawalTermsChanged
	}
	if c.TreasuryBalanceSun < c.BurnBudgetSun {
		return NileTransferPlan{}, nileEstimateUnavailable("insufficient treasury TRX")
	}
	return NileTransferPlan{
		Transfer: tronnative.Transfer{
			Sender: sender, Recipient: recipient, Reference: c.Reference, Expiration: c.Reference.Timestamp + tronnative.Lifetime.Milliseconds(),
			TokenContract: c.Contract, TokenAtoms: c.TokenAtoms, FeeLimitSun: limit,
		},
		BudgetSun: c.BurnBudgetSun, ExpiresAt: time.UnixMilli(c.Reference.Timestamp).Add(depositPreviewTTL),
	}, nil
}
