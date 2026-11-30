package chainassets

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
)

func TestNileTRXWithdrawalResourceCost(t *testing.T) {
	// Use a non-unit creation multiplier to distinguish ordinary bandwidth
	// from the activated-by-transfer path even if Nile governance changes it.
	tariffs := nileBandwidthTariffs{price: 1_000, creation: 1_000_000, creationFallback: 100_000, creationMultiplier: 2}
	for _, tc := range []struct {
		name                                                string
		active                                              bool
		staked, free, wantBandwidth, wantBurn, wantFallback int64
	}{
		{"ordinary fully staked", true, 266, 0, 266, 0, 266_000},
		{"ordinary fully free", true, 0, 266, 266, 0, 266_000},
		{"two partial allowances burn full cost", true, 265, 265, 266, 266_000, 266_000},
		{"activation fully staked", false, 532, 0, 532, 1_000_000, 1_100_000},
		{"activation cannot use free allowance", false, 531, 600, 532, 1_100_000, 1_100_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NileTRXTransferCost{ActiveRecipient: tc.active, Bandwidth: 266, StakedAvailable: tc.staked, FreeAvailable: tc.free}
			if err := tariffs.apply(&c); err != nil || c.Bandwidth != tc.wantBandwidth || c.EstimatedBurnSun != tc.wantBurn || c.BurnWithoutBandwidthSun != tc.wantFallback {
				t.Fatalf("cost = %+v, err = %v", c, err)
			}
		})
	}
	for _, active := range []bool{true, false} {
		if err := tariffs.apply(&NileTRXTransferCost{ActiveRecipient: active, Bandwidth: math.MaxInt64}); err == nil {
			t.Fatalf("accepted bandwidth overflow (active %v)", active)
		}
	}
}

func TestNileWithdrawalDistinguishesUnactivatedFromBadResponse(t *testing.T) {
	const address = "412461517cf642358c8c0650b2cbccee4c31e16d7d"
	for _, tc := range []struct {
		body            string
		active, wantErr bool
	}{
		{`{}`, false, false},
		{`{"address":"` + address + `"}`, true, false},
		{`{"balance":10}`, false, true},
		{`{"address":"41913e6da20b97589625ae499b6eb17941e5938405"}`, false, true},
		{`{"address":"` + address + `","type":"Contract"}`, false, true},
	} {
		read := func(_ string, _ map[string]any, dst any) error {
			return json.Unmarshal([]byte(tc.body), dst)
		}
		active, err := nileWithdrawalRecipientActive(read, address)
		if active != tc.active || (err != nil) != tc.wantErr {
			t.Errorf("%s: active=%v, error=%v", tc.body, active, err)
		}
	}
}

func TestNileWithdrawalFitsNetAcrossAmountEncodingBoundary(t *testing.T) {
	head := tronnative.Head{ID: "00000000045c3affcb99659f53f5a973d97a5bc7d71730874276ddace5d8b29d", Height: 73153279, Timestamp: 1796004741000}
	// 16,383 sun takes two varint bytes. The next sun needs three bytes,
	// raising the burn budget by 1,000 sun.
	c := NileTRXTransferCost{Reference: head, AmountSun: 16384 + 266000, SunPerBandwidth: 1000}
	net, budget, bandwidth, err := c.fitNileWithdrawal(nileResourceOwner, tronOwner)
	if err != nil || net != 16383 || budget != 266000 || bandwidth != 266 {
		t.Fatalf("boundary quote: net=%d budget=%d bandwidth=%d err=%v", net, budget, bandwidth, err)
	}
	c.AmountSun = 265000
	if _, _, _, err := c.fitNileWithdrawal(nileResourceOwner, tronOwner); err == nil {
		t.Fatal("expected insufficient budget even for one sun")
	}
}

func TestNileActivationOnlyWarnsForAdditionalBurn(t *testing.T) {
	c := NileTRXTransferCost{SunPerBandwidth: 1000, ActivationSun: 50000, BurnWithoutBandwidthSun: 60000, creationMultiplier: 1}
	// With exhausted ordinary bandwidth the same regular transfer would cost
	// more than this activation. The fee is budgeted but there is no surcharge.
	extra, estimated, err := c.activationPremium(267)
	if err != nil || extra != 0 || estimated != 60000 {
		t.Fatal(extra, estimated, err)
	}
	c.FreeAvailable = 267
	extra, estimated, err = c.activationPremium(267)
	if err != nil || extra != 60000 || estimated != 60000 {
		t.Fatal(extra, estimated, err)
	}
	c.AmountSun = c.BurnWithoutBandwidthSun
	if _, _, _, _, err = c.withdrawalBudget(nileResourceOwner, tronOwner); err == nil {
		t.Fatal("accepted zero payout after activation")
	}
}
