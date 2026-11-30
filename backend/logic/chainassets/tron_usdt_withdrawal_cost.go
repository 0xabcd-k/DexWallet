package chainassets

import (
	"context"
	"encoding/hex"
	"math"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
)

// NileUSDTTransferCost describes network burn for a simulated single-signer
// transfer at the sampled prices. The signed fee_limit only bounds Energy.
type NileUSDTTransferCost struct {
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
	var empty NileUSDTTransferCost
	if s.NileUSDTContract() != NileDepositUSDTContract {
		return empty, nileEstimateUnavailable("configure the verified Nile test USDT contract")
	}
	from, err := tronnative.AddressBytes(sender)
	if err != nil || sender == recipient || feeLimitSun <= 0 {
		return empty, badTarget("expected a Nile treasury, a distinct payee and a positive Energy fee limit")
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
	active, err := nileWithdrawalRecipientActive(read, toHex)
	if err != nil {
		return empty, err
	}
	if !active {
		return empty, apperror.New(apperror.WithdrawalNileAccountRequired, nil)
	}

	tx := tronnative.Transfer{
		Sender: sender, Recipient: recipient, Reference: head, Expiration: head.Timestamp + tronnative.Lifetime.Milliseconds(),
		TokenContract: NileDepositUSDTContract, TokenAtoms: atoms, FeeLimitSun: feeLimitSun,
	}
	raw, err := tx.Raw()
	if err != nil {
		return empty, err
	}
	usage, err := estimateNileTokenEnergy(read, fromHex, toHex, tx)
	if err != nil {
		return empty, err
	}
	token, _ := tronnative.AddressBytes(tx.TokenContract)
	balanceCall := nileTriggerValue{Owner: fromHex, Contract: hex.EncodeToString(token), Data: balanceOfSelector + strings.Repeat("0", 24) + toHex[2:]}
	_, balance, err := balanceCall.simulate(read)
	if err != nil {
		return empty, err
	}
	resources, err := readNileTreasuryResources(read, fromHex)
	if err != nil {
		return empty, err
	}
	c := NileUSDTTransferCost{
		Reference: head, Contract: tx.TokenContract, Sender: sender, Recipient: recipient,
		TokenAtoms: atoms, RecipientBalanceAtoms: balance.String(), TreasuryBalanceSun: treasury.Balance,
		Bandwidth: int64(tronnative.SingleSignatureBandwidth(raw)), EnergyFeeLimitSun: feeLimitSun,
	}
	if err = c.price(usage, resources); err != nil {
		return empty, err
	}
	if time.Now().UnixMilli() >= head.Timestamp+depositPreviewTTL.Milliseconds() {
		return empty, nileEstimateUnavailable("Nile USDT cost snapshot expired")
	}
	return c, nil
}
