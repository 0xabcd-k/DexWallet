package chainassets

import (
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
)

func TestNileUSDTWithdrawalResourceCosts(t *testing.T) {
	usage := nileEnergyEstimate{Energy: 14650, SunPerEnergy: 100, SunPerBandwidth: 1000}
	for _, tc := range []struct {
		name                                            string
		energy, staked, free, energyBurn, bandwidthBurn int64
	}{
		{"covered by free bandwidth and available Energy", 14650, 0, 345, 0, 0},
		{"partial Energy and full staked bandwidth", 10000, 345, 0, 465000, 0},
		{"partial bandwidth allowances cannot be combined", 10000, 214, 244, 465000, 345000},
		{"fully burned", 0, 0, 0, 1465000, 345000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NileUSDTTransferCost{Bandwidth: 345, EnergyFeeLimitSun: 3000000}
			r := nileTreasuryResources{EnergyLimit: tc.energy + 10, EnergyUsed: 10, NetLimit: tc.staked, FreeNetLimit: &tc.free}
			if err := c.price(usage, r); err != nil {
				t.Fatal(err)
			}
			if c.ExpectedEnergyBurnSun != tc.energyBurn || c.ExpectedBandwidthBurnSun != tc.bandwidthBurn || c.ExpectedBurnSun != tc.energyBurn+tc.bandwidthBurn || c.BurnBudgetSun != 3345000 {
				t.Fatalf("unexpected burn: %+v", c)
			}
		})
	}
	var free int64
	r := nileTreasuryResources{FreeNetLimit: &free}
	c := NileUSDTTransferCost{Bandwidth: 345, EnergyFeeLimitSun: math.MaxInt64}
	if err := c.price(usage, r); err == nil {
		t.Fatal("accepted overflowing budget")
	}
	c.EnergyFeeLimitSun = 3000000
	usage.SunPerBandwidth = 0
	if err := c.price(usage, r); err == nil {
		t.Fatal("missing bandwidth tariff")
	}
}

func TestNileUSDTWithdrawalHistoricalCost(t *testing.T) {
	raw, err := os.ReadFile("testdata/nile-usdt-withdrawal-cost.json")
	if err != nil {
		t.Fatal(err)
	}
	var samples []NileUSDTTransferCost
	if err = json.Unmarshal(raw, &samples); err != nil || len(samples) != 2 {
		t.Fatal("expected two captured simulations", err)
	}
	raw, err = os.ReadFile("../chainreceipt/testdata/tron-payout-usdt-fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var history struct {
		Intent struct {
			Sender, Recipient, TokenContract, TokenAtoms, TxID, RawHex string
			FeeLimitSun                                                int64
		}
		Evidence struct {
			Info struct {
				ID      string
				Fee     int64
				Receipt struct {
					Result        string
					Energy        int64 `json:"energy_usage_total"`
					EnergyBurn    int64 `json:"energy_fee"`
					BandwidthBurn int64 `json:"net_fee"`
				}
			}
		}
	}
	if err = json.Unmarshal(raw, &history); err != nil {
		t.Fatal(err)
	}
	p, info := history.Intent, history.Evidence.Info
	wire, err := hex.DecodeString(p.RawHex)
	if err != nil || tronnative.TxID(wire) != p.TxID || info.ID != p.TxID || info.Receipt.Result != "SUCCESS" {
		t.Fatal("historical transfer not identified", err)
	}
	held, first := samples[0], samples[1]
	if p.TokenContract != NileDepositUSDTContract || held.Contract != p.TokenContract || held.Sender != p.Sender || held.Recipient != p.Recipient || held.TokenAtoms != p.TokenAtoms || held.EnergyFeeLimitSun != p.FeeLimitSun || held.RecipientBalanceAtoms == "0" {
		t.Fatal("historical payment and current simulation differ")
	}
	if held.Energy != info.Receipt.Energy || held.Bandwidth != int64(tronnative.SingleSignatureBandwidth(wire)) || held.ExpectedEnergyBurnSun != info.Receipt.EnergyBurn || held.ExpectedBandwidthBurnSun != info.Receipt.BandwidthBurn || held.ExpectedBurnSun != info.Fee {
		t.Fatal("estimated resources differ from this comparable solidified transfer")
	}
	if first.RecipientBalanceAtoms != "0" || first.Recipient == held.Recipient || first.Contract != held.Contract || first.TokenAtoms != held.TokenAtoms || first.Energy <= held.Energy || first.Bandwidth != held.Bandwidth || first.EnergyFeeLimitSun != held.EnergyFeeLimitSun {
		t.Fatal("expected separately simulated first receipt")
	}
	for _, sample := range samples {
		cost := NileUSDTTransferCost{Bandwidth: sample.Bandwidth, EnergyFeeLimitSun: sample.EnergyFeeLimitSun}
		if err := cost.price(nileEnergyEstimate{sample.Energy, sample.SunPerEnergy, sample.SunPerBandwidth}, nileTreasuryResources{NetLimit: sample.StakedBandwidth, FreeNetLimit: &sample.FreeBandwidth, EnergyLimit: sample.AvailableEnergy}); err != nil || cost.ExpectedBurnSun != sample.ExpectedBurnSun || cost.BurnBudgetSun != sample.BurnBudgetSun {
			t.Fatal("captured cost", err)
		}
	}
}
