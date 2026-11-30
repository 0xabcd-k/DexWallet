package chainassets

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
)

// NileTRXTransferCost describes the platform's single-signature transfer at current
// Nile tariffs. Both burn amounts are network costs, prior to any user fee policy.
type NileTRXTransferCost struct {
	Reference                                 tronnative.Head
	AmountSun, TreasuryBalanceSun             int64
	ActiveRecipient                           bool
	Bandwidth, StakedAvailable, FreeAvailable int64
	SunPerBandwidth, ActivationSun            int64
	EstimatedBurnSun, BurnWithoutBandwidthSun int64
}

type nileBandwidthTariffs struct {
	price, creation, creationFallback, creationMultiplier int64
}

func readNileBandwidthTariffs(read nileQuoteRead) (nileBandwidthTariffs, error) {
	var params struct {
		ChainParameter []struct {
			Key   string
			Value int64
		}
	}
	var t nileBandwidthTariffs
	if err := read("getchainparameters", map[string]any{}, &params); err != nil {
		return t, err
	}
	for _, p := range params.ChainParameter {
		switch p.Key {
		case "getTransactionFee":
			t.price = p.Value
		case "getCreateNewAccountFeeInSystemContract":
			t.creation = p.Value
		case "getCreateAccountFee":
			t.creationFallback = p.Value
		case "getCreateNewAccountBandwidthRate":
			t.creationMultiplier = p.Value
		}
	}
	if t.price <= 0 || t.creation <= 0 || t.creationFallback <= 0 || t.creationMultiplier <= 0 {
		return t, nileEstimateUnavailable("incomplete Nile bandwidth or activation tariffs")
	}
	return t, nil
}

// Free bandwidth also depends on the network-wide public pool at inclusion.
func (c NileTRXTransferCost) ordinaryBurn(bandwidth, fullBurn int64) int64 {
	if c.StakedAvailable >= bandwidth || c.FreeAvailable >= bandwidth {
		return 0
	}
	return fullBurn
}

func (t nileBandwidthTariffs) apply(c *NileTRXTransferCost) error {
	if c.ActiveRecipient {
		if c.Bandwidth > math.MaxInt64/t.price {
			return nileEstimateUnavailable("Nile bandwidth cost overflows sun")
		}
		c.BurnWithoutBandwidthSun = c.Bandwidth * t.price
		c.EstimatedBurnSun = c.ordinaryBurn(c.Bandwidth, c.BurnWithoutBandwidthSun)
		return nil
	}
	if c.Bandwidth > math.MaxInt64/t.creationMultiplier || t.creation > math.MaxInt64-t.creationFallback {
		return nileEstimateUnavailable("Nile account creation cost overflow")
	}
	c.Bandwidth *= t.creationMultiplier
	c.ActivationSun = t.creation
	c.BurnWithoutBandwidthSun = t.creation + t.creationFallback
	c.EstimatedBurnSun = t.creation
	if c.StakedAvailable < c.Bandwidth {
		c.EstimatedBurnSun = c.BurnWithoutBandwidthSun
	}
	return nil
}

// NileTRXWithdrawalCost estimates a fixed TRX transfer from a platform wallet without signing it.
func (s *Service) NileTRXWithdrawalCost(ctx context.Context, sender, recipient string, sun int64) (NileTRXTransferCost, error) {
	var zero NileTRXTransferCost
	from, err := tronnative.AddressBytes(sender)
	if err != nil {
		return zero, badTarget("invalid Nile platform address")
	}
	to, err := tronnative.AddressBytes(recipient)
	if err != nil || sender == recipient || sun <= 0 {
		return zero, badTarget("expected a different Nile wallet and a positive TRX amount")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	n, e, err := s.nileFull(ctx)
	if err != nil {
		return zero, apperror.New(apperror.ServiceUnavailable, err)
	}
	head, err := s.nileDepositHead(ctx, n, e)
	if err != nil {
		return zero, err
	}
	tx := tronnative.Transfer{Sender: sender, Recipient: recipient, Sun: sun, Reference: head, Expiration: head.Timestamp + tronnative.Lifetime.Milliseconds()}
	raw, err := tx.Raw()
	if err != nil {
		return zero, err
	}

	read := s.nileQuoteReader(ctx, n, e)
	fromHex, toHex := hex.EncodeToString(from), hex.EncodeToString(to)
	account := map[string]any{"address": fromHex}
	var treasury nileQuoteAccount
	if err := read("getaccount", account, &treasury); err != nil {
		return zero, err
	}
	if !strings.EqualFold(treasury.Address, fromHex) || !treasury.singleOwnerWallet(fromHex) || treasury.Balance < 0 {
		return zero, nileEstimateUnavailable("expected the configured single-owner Nile treasury")
	}
	active, err := nileWithdrawalRecipientActive(read, toHex)
	if err != nil {
		return zero, err
	}

	var resources struct {
		NetLimit, NetUsed, FreeNetUsed int64
		FreeNetLimit                   *int64
	}
	if err := read("getaccountresource", account, &resources); err != nil {
		return zero, err
	}
	if resources.FreeNetLimit == nil || *resources.FreeNetLimit < 0 || resources.FreeNetUsed < 0 || resources.NetLimit < 0 || resources.NetUsed < 0 {
		return zero, nileEstimateUnavailable("invalid Nile bandwidth allowances")
	}
	tariffs, err := readNileBandwidthTariffs(read)
	if err != nil {
		return zero, err
	}
	c := NileTRXTransferCost{
		Reference:          head,
		AmountSun:          sun,
		TreasuryBalanceSun: treasury.Balance,
		ActiveRecipient:    active,
		Bandwidth:          int64(tronnative.SingleSignatureBandwidth(raw)),
		StakedAvailable:    max(0, resources.NetLimit-resources.NetUsed),
		FreeAvailable:      max(0, *resources.FreeNetLimit-resources.FreeNetUsed),
		SunPerBandwidth:    tariffs.price,
	}
	if err := tariffs.apply(&c); err != nil {
		return zero, err
	}
	if time.Now().UnixMilli() >= head.Timestamp+depositPreviewTTL.Milliseconds() {
		return zero, nileEstimateUnavailable("Nile withdrawal resource snapshot expired")
	}
	return c, nil
}

var errNileRecipientType = errors.New("expected an ordinary Nile receiving account")

func nileWithdrawalRecipientActive(read nileQuoteRead, recipientHex string) (bool, error) {
	var destination map[string]json.RawMessage
	if err := read("getaccount", map[string]any{"address": recipientHex}, &destination); err != nil {
		return false, err
	}
	if len(destination) == 0 {
		return false, nil
	}
	var address, kind string
	if json.Unmarshal(destination["address"], &address) != nil || !strings.EqualFold(address, recipientHex) {
		return false, nileEstimateUnavailable("incorrect Nile recipient account response")
	}
	if val, ok := destination["type"]; ok {
		if json.Unmarshal(val, &kind) != nil || (kind != "Normal" && kind != "AssetIssue" && kind != "Contract") {
			return false, nileEstimateUnavailable("invalid Nile recipient account type")
		}
		if kind != "Normal" {
			return false, apperror.New(apperror.InvalidArgument, errNileRecipientType)
		}
	}
	return true, nil
}
