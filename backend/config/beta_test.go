package config

import (
	"strings"
	"testing"
)

func TestIsolatedBetaConfig(t *testing.T) {
	t.Setenv("DEXWALLET_ID_SECRET", "test-only-key123")
	t.Setenv("DEXWALLET_MYSQL_DSN", "wallet_app:test@tcp(wallet-db:3306)/dexwallet_beta")
	t.Setenv("DEXWALLET_TOKEN_SECRET", strings.Repeat("a", 32))
	t.Setenv("DEXWALLET_AUTH_SECRET", strings.Repeat("b", 32))
	t.Setenv("DEXWALLET_RECEIVE_CODE_SECRET", strings.Repeat("c", 32))
	t.Setenv("DEXWALLET_TELEGRAM_BOT_TOKEN", "beta_"+strings.Repeat("d", 64))
	cfg, err := Load("../../deploy/beta/beta.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Config){
		"non-beta database":                 func(c *Config) { c.MySQL.DSN = "wallet_app:test@tcp(wallet-db:3306)/other" },
		"migration user":                    func(c *Config) { c.MySQL.DSN = "wallet_migrate:test@tcp(wallet-db:3306)/dexwallet_beta" },
		"App origin":                        func(c *Config) { c.CORSOrigins = []string{"https://localhost"} },
		"development mode":                  func(c *Config) { c.Mode = "dev" },
		"production with simulated rewards": func(c *Config) { c.Environment = "production" },
		"development replay":                func(c *Config) { c.Auth.TelegramDevelopment = true },
		"external bot":                      func(c *Config) { c.Auth.BotToken = "123456:fake" },
	} {
		t.Run(name, func(t *testing.T) {
			c, auth := cfg, *cfg.Auth
			c.Auth = &auth
			change(&c)
			if c.Check() == nil {
				t.Fatal("unsafe beta configuration accepted")
			}
		})
	}
}
