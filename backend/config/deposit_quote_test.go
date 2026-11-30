package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
)

func TestTestnetDepositQuoteConfiguration(t *testing.T) {
	t.Setenv("DEXWALLET_ID_SECRET", "test-only-key123")
	t.Setenv("DEXWALLET_MYSQL_DSN", "test@tcp(localhost:3306)/test")
	raw, err := os.ReadFile("../api/etc/platform.yaml")
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, []byte(`
ChainAssets:
  Networks:
    - Network: ton-testnet
      TestUSDTContract: "0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e"
      URL: "http://127.0.0.1:1"
    - Network: tron-nile
      TestUSDTContract: TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn
      URL: "http://127.0.0.1:1"
    - Network: base-sepolia
      URL: "http://127.0.0.1:1"
    - Network: solana-devnet
      URL: "http://127.0.0.1:1"
      TestUSDTContract: 2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5
  DepositQuotes:
    Version: example-1
    AsOf: 100
    ValidUntil: 200
    TONTestUSDT:
      PlatformWallet: "0:100769e6dae579cfbc5ca1637c88d6c83a6c2195b3e571f1e35f20b45b2fa4d0"
      TonAPIURL: "https://testnet.tonapi.io"
    TONNative:
      PlatformWallet: "0:100769e6dae579cfbc5ca1637c88d6c83a6c2195b3e571f1e35f20b45b2fa4d0"
      TonAPIURL: "https://testnet.tonapi.io"
    TRONTestUSDT:
      ResourceOwner: TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH
      Recipient: TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH
    TRONTRX:
      ResourceOwner: TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH
      Recipient: TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH
    BaseETH:
      FeePayer: "0xa59C992Aa84657df4EbFF6F04E11a1632f6DB1FA"
      Recipient: "0xa59C992Aa84657df4EbFF6F04E11a1632f6DB1FA"
    BaseUSDC:
      FeePayer: "0xa59C992Aa84657df4EbFF6F04E11a1632f6DB1FA"
      Recipient: "0xa59C992Aa84657df4EbFF6F04E11a1632f6DB1FA"
    SolanaSOL:
      FeePayer: DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN
      Recipient: 7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5
    SolanaUSDC:
      FeePayer: DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN
      Recipient: 7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5
    SolanaTestUSDT:
      FeePayer: DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN
      Recipient: 7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5
    Assets:
      - AssetID: ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e
        USDPerCoin: "0.98"
        EstimatedGas: "0.001"
      - AssetID: ton-testnet:ton
        USDPerCoin: "1"
        EstimatedGas: "0.001"
      - AssetID: solana-devnet:usdt:2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5
        USDPerCoin: "0.98"
        EstimatedGas: "0"
      - AssetID: solana-devnet:usdc
        USDPerCoin: "1"
        EstimatedGas: "0"
      - AssetID: solana-devnet:sol
        USDPerCoin: "100"
        EstimatedGas: "0.00001"
      - AssetID: base-sepolia:usdc
        USDPerCoin: "0.98"
        EstimatedGas: "0.00001"
      - AssetID: tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn
        USDPerCoin: "1"
        EstimatedGas: "0.1"
      - AssetID: tron-nile:trx
        USDPerCoin: "0.30"
        EstimatedGas: "0.1"
      - AssetID: base-sepolia:eth
        USDPerCoin: "2000"
        EstimatedGas: "0.0001"
`)...)
	path := filepath.Join(t.TempDir(), "quote.yaml")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	source, err := chainassets.New(cfg.ChainAssets, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	for _, asset := range []string{"ton-testnet:ton", "ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e", chainassets.NileUSDT("TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn").ID, chainassets.TRONNileTRX, chainassets.BaseSepoliaETH, "base-sepolia:usdc", "solana-devnet:sol", "solana-devnet:usdc", "solana-devnet:usdt:2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5"} {
		quote, err := source.PreviewDeposit(asset, "0.01", time.Unix(120, 0))
		if err != nil || !quote.WalletFeePreview {
			t.Fatal(quote, err)
		}
	}
	for _, env := range [][2]string{{"prod", "dev"}, {"local", "pro"}} {
		cfg.Environment, cfg.Mode = env[0], env[1]
		if err := cfg.Check(); err == nil {
			t.Fatal("test prices accepted", env)
		}
	}
}

func TestWithdrawalPinsDevnetTestMintAndPrices(t *testing.T) {
	t.Setenv("DEXWALLET_ID_SECRET", "test-only-key123")
	t.Setenv("DEXWALLET_MYSQL_DSN", "test@tcp(localhost:3306)/test")
	c, err := Load("../api/etc/platform.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const mint = "2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5"
	c.Withdrawal = &withdrawal.Config{TestUSDTMint: mint, Treasury: "DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN", MinUSD: "5", MaxUSD: "25", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
	c.ChainAssets.Networks = []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: "http://127.0.0.1:1", TestUSDTContract: mint}}
	c.ChainAssets.DepositQuotes = &chainassets.DepositQuoteConfig{Version: "wd-rates", AsOf: 100, ValidUntil: 200, Assets: []chainassets.DepositQuoteRate{
		{AssetID: chainassets.SolanaDevnetSOL, USDPerCoin: "100", EstimatedGas: "0.000005"},
		{AssetID: c.Withdrawal.TestUSDTAssetID(), USDPerCoin: "0.98", EstimatedGas: "0"},
	}}
	if err = c.Check(); err != nil {
		t.Fatal(err)
	}
	c.Withdrawal.TestUSDTMint = c.Withdrawal.Treasury
	if err = c.Check(); err == nil {
		t.Fatal("target differs from catalog")
	}
	c.Withdrawal.TestUSDTMint = mint
	c.ChainAssets.DepositQuotes.Assets[1].AssetID = chainassets.SolanaDevnetUSDC
	if err = c.Check(); err == nil {
		t.Fatal("USDC price accepted for test USDT")
	}
}

func TestIndependentBaseETHWithdrawalPreview(t *testing.T) {
	t.Setenv("DEXWALLET_ID_SECRET", "test-only-key123")
	t.Setenv("DEXWALLET_MYSQL_DSN", "test@tcp(localhost:3306)/test")
	c, err := Load("../api/etc/platform.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c.Withdrawal = &withdrawal.Config{BaseETHPreviewTreasury: "0xa59C992Aa84657df4EbFF6F04E11a1632f6DB1FA", MinUSD: "5", MaxUSD: "25"}
	c.ChainAssets.Networks = []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: "http://127.0.0.1:1"}}
	c.ChainAssets.DepositQuotes = &chainassets.DepositQuoteConfig{Version: "test-fees", AsOf: 100, ValidUntil: 200, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "2000", EstimatedGas: "0"}}}
	if err = c.Check(); err != nil {
		t.Fatal(err)
	}
	c.Withdrawal.EnableBaseUSDCPreview = true
	if c.Check() == nil {
		t.Fatal("Base USDC preview enabled without USDC price")
	}
	c.ChainAssets.DepositQuotes.Assets = append(c.ChainAssets.DepositQuotes.Assets, chainassets.DepositQuoteRate{AssetID: "base-sepolia:usdc", USDPerCoin: "0.98", EstimatedGas: "0"})
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	c.Withdrawal.EnableBaseUSDCPreview = false
	c.Withdrawal.EnableBaseETH = true
	if c.Check() == nil {
		t.Fatal("Base payout enabled without an explicit risk policy")
	}
	c.Withdrawal.Risk = risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	c.Withdrawal.EnableBaseETH = false
	c.Withdrawal.EnableBaseUSDC = true
	if err := c.Check(); err != nil {
		t.Fatal("independent Base USDC payout", err)
	}
	c.Withdrawal.Risk = risk.Config{}
	if c.Check() == nil {
		t.Fatal("Base USDC payout enabled without explicit risk")
	}
	c.Withdrawal.EnableBaseUSDC = false
	c.Withdrawal.EnableUSDC = true
	if c.Check() == nil {
		t.Fatal("Solana token enabled without a treasury")
	}
	c.Withdrawal.EnableUSDC = false
	c.Withdrawal.BaseETHPreviewTreasury = "0x0000000000000000000000000000000000000000"
	if c.Check() == nil {
		t.Fatal("zero Base treasury accepted")
	}
	c.Withdrawal.BaseETHPreviewTreasury = "0xa59C992Aa84657df4EbFF6F04E11a1632f6DB1FA"
	c.ChainAssets.DepositQuotes = nil
	if c.Check() == nil {
		t.Fatal("Base preview enabled without ETH/USD")
	}
}

func TestIndependentNileTRXWithdrawalPreview(t *testing.T) {
	t.Setenv("DEXWALLET_ID_SECRET", "test-only-key123")
	t.Setenv("DEXWALLET_MYSQL_DSN", "test@tcp(localhost:3306)/test")
	c, err := Load("../api/etc/platform.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c.Withdrawal = &withdrawal.Config{NileTRXPreviewTreasury: "TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH", MinUSD: "5", MaxUSD: "25"}
	c.ChainAssets.Networks = []chainassets.Endpoint{{Network: chainassets.TRONNile, URL: "http://127.0.0.1:1"}}
	if c.Check() == nil {
		t.Fatal("Nile preview enabled without a TRX/USD rate")
	}
	c.ChainAssets.DepositQuotes = &chainassets.DepositQuoteConfig{Version: "test-fees", AsOf: 100, ValidUntil: 200, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.TRONNileTRX, USDPerCoin: "0.30", EstimatedGas: "0"}}}
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	c.Withdrawal.EnableNileTRX = true
	if c.Check() == nil {
		t.Fatal("Nile payout accepted without risk configuration")
	}
	c.Withdrawal.Risk = risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	c.Withdrawal.EnableNileTRX = false
	c.Withdrawal.NileUSDTEnergyLimitSun = 3000000
	if c.Check() == nil {
		t.Fatal("token enabled without matching contract or rate")
	}
	c.ChainAssets.Networks[0].TestUSDTContract = chainassets.NileDepositUSDTContract
	if c.Check() == nil {
		t.Fatal("token enabled without its own dollar rate")
	}
	c.ChainAssets.DepositQuotes.Assets = append(c.ChainAssets.DepositQuotes.Assets, chainassets.DepositQuoteRate{AssetID: chainassets.NileWithdrawalUSDT, USDPerCoin: "0.98", EstimatedGas: "0"})
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	c.Withdrawal.NileTRXPreviewTreasury = ""
	if c.Check() == nil {
		t.Fatal("Nile payout accepted without a treasury")
	}
	c.Withdrawal.NileTRXPreviewTreasury = "not a wallet"
	if c.Check() == nil {
		t.Fatal("invalid Nile treasury accepted")
	}
}

func TestTONWithdrawalPreviewConfiguration(t *testing.T) {
	t.Setenv("DEXWALLET_ID_SECRET", "test-only-key123")
	t.Setenv("DEXWALLET_MYSQL_DSN", "test@tcp(localhost:3306)/test")
	base, err := os.ReadFile("../api/etc/platform.yaml")
	if err != nil {
		t.Fatal(err)
	}
	raw := append(base, []byte(`
ChainAssets:
  Networks:
    - Network: ton-testnet
      URL: "http://127.0.0.1:1"
  Timeout: 25s
  DepositQuotes:
    Version: ton-preview-test
    AsOf: 100
    ValidUntil: 200
    Assets:
      - AssetID: ton-testnet:ton
        USDPerCoin: "10"
        EstimatedGas: "0"
Withdrawal:
  MinUSD: "0.11"
  MaxUSD: "5.00"
  TONPreview:
    Treasury: "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212"
    TonAPIURL: "https://testnet.tonapi.io"
    FeeBudgetNano: 1000000
`)...)
	path := filepath.Join(t.TempDir(), "preview.yaml")
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Withdrawal.TONPreview == nil || c.Withdrawal.TONPreview.FeeBudgetNano != 1000000 || c.Withdrawal.Treasury != "" {
		t.Fatal("invalid preview-only configuration")
	}
	c.Withdrawal.TONPreview.FeeBudgetNano = 0
	if c.Check() == nil {
		t.Fatal("missing TON fee cap accepted")
	}
	c.Withdrawal.TONPreview.FeeBudgetNano = 1000000
	c.Withdrawal.TONPreview.JettonFeeBudgetNano = 5000000
	if c.Check() == nil {
		t.Fatal("enabled test USDT withdrawal without the pinned test master")
	}
	c.ChainAssets.Networks[0].TestUSDTContract = chainassets.TONDepositTestMaster
	if c.Check() == nil {
		t.Fatal("enabled test USDT withdrawal without a USDT/USD rate")
	}
	c.ChainAssets.DepositQuotes.Assets = append(c.ChainAssets.DepositQuotes.Assets, chainassets.DepositQuoteRate{AssetID: chainassets.TONDepositTestUSDT, USDPerCoin: "2", EstimatedGas: "0"})
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	c.ChainAssets.DepositQuotes = nil
	if c.Check() == nil {
		t.Fatal("missing TON/USD rate accepted")
	}
}
