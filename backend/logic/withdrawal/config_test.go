package withdrawal

import (
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
)

func TestWithdrawalConfigurationRequiresExplicitLocalLimitsAndRisk(t *testing.T) {
	base := Config{Treasury: "DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN", MinUSD: "5.00", MaxUSD: "25", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Review}}
	if err := base.Check("local", "dev"); err != nil {
		t.Fatal(err)
	}
	if err := base.Check("production", "pro"); err == nil {
		t.Fatal("production enabled")
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.EnableTON = true },
		func(c *Config) { c.MinUSD = "0" },
		func(c *Config) { c.MaxUSD = "4.99" },
		func(c *Config) { c.MaxUSD = "25.001" },
		func(c *Config) { c.TestUSDTMint = "invalid" },
		func(c *Config) { c.TestUSDTMint = "4zMMC9srt5Ri5X14GAgXhaHii3GnPAEERYPJgZJDncDU" },
		func(c *Config) { c.Treasury = "invalid" },
		func(c *Config) { c.Risk = risk.Config{} },
	} {
		cfg := base
		change(&cfg)
		if err := cfg.Check("local", "dev"); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
}
