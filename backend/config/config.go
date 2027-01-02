package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/background"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/beta"
	"github.com/0xabcd-k/DexWallet/backend/logic/auth"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	"github.com/0xabcd-k/DexWallet/backend/logic/support"
	"github.com/0xabcd-k/DexWallet/backend/logic/task"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	"github.com/0xabcd-k/DexWallet/backend/session"
	"github.com/go-sql-driver/mysql"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/rest"
)

type Config struct {
	Support               support.Config                     `json:"-"`
	Withdrawal            *withdrawal.Config                 `json:",optional"`
	TRONReceiptListener   *chainreceipt.TRONListenerConfig   `json:",optional"`
	BaseReceiptListener   *chainreceipt.BaseListenerConfig   `json:",optional"`
	SolanaReceiptListener *chainreceipt.SolanaListenerConfig `json:",optional"`
	TONReceiptListener    *chainreceipt.TONListenerConfig    `json:",optional"`
	rest.RestConf
	Environment       string
	CORSOrigins       []string                        `json:",optional"`
	ChainAssets       chainassets.Config              `json:",optional"`
	RewardRisk        risk.Config                     `json:",optional"`
	Tasks             task.Config                     `json:",optional"`
	Transfer          transfer.Config                 `json:",optional"`
	TRONRecovery      *chainsend.TRONRecoveryConfig   `json:",optional"`
	BaseRecovery      *chainsend.BaseRecoveryConfig   `json:",optional"`
	SolanaRecovery    *chainsend.SolanaRecoveryConfig `json:",optional"`
	TONRecovery       *chainsend.RecoveryConfig       `json:",optional"`
	Background        *background.Config              `json:",optional"`
	Backoffice        *backoffice.Config              `json:",optional"`
	Auth              *auth.Config                    `json:",optional"`
	Session           *session.Config                 `json:",optional"`
	IDSecret          string                          `json:",optional"`
	DependencyTimeout time.Duration                   `json:",default=3s"`
	ProbeTimeout      time.Duration                   `json:",default=1s"`
	ProbeInterval     time.Duration                   `json:",default=5s"`
	ProbeFreshness    time.Duration                   `json:",default=15s"`
	ShutdownTimeout   time.Duration                   `json:",default=30s"`
	MySQL             MySQL
	Redis             Redis
	RocketMQ          RocketMQ
}
type MySQL struct {
	DSN     string `json:",optional"`
	MaxOpen int    `json:",default=20"`
	MaxIdle int    `json:",default=5"`
}
type Redis struct {
	Enabled  bool
	Required bool
	Address  string `json:",optional"`
	Password string `json:",optional"`
	DB       int    `json:",default=0"`
}
type RocketMQ struct {
	Enabled       bool
	Required      bool
	NameServers   []string `json:",optional"`
	BrokerAddress string   `json:",optional"`
	AccessKey     string   `json:",optional"`
	SecretKey     string   `json:",optional"`
}

func Load(path string) (Config, error) {
	var c Config
	// Inject secrets after parsing. Repeated loads must not reuse cached env-tag values.
	if err := conf.Load(path, &c); err != nil {
		return c, fmt.Errorf("load config %q: %w", path, err)
	}
	c.MySQL.DSN = os.Getenv("DEXWALLET_MYSQL_DSN")
	c.Support = support.Config{
		URL: os.Getenv("DEXWALLET_SUPPORT_URL"), ProjectIdx: os.Getenv("DEXWALLET_SUPPORT_PROJECT_IDX"),
		APIKey: os.Getenv("DEXWALLET_SUPPORT_API_KEY"), WebhookSecret: os.Getenv("DEXWALLET_SUPPORT_WEBHOOK_SECRET"),
	}
	c.IDSecret = os.Getenv("DEXWALLET_ID_SECRET")
	c.ChainAssets.LoadEnvironment()
	c.Transfer.ReceiveSecret = os.Getenv("DEXWALLET_RECEIVE_CODE_SECRET")
	if c.Session != nil {
		c.Session.Secret = os.Getenv("DEXWALLET_TOKEN_SECRET")
	}
	if c.Backoffice != nil {
		c.Backoffice.WebhookSeed = os.Getenv("DEXWALLET_MERCHANT_WEBHOOK_SEED")
		c.Backoffice.AdminSecret = os.Getenv("DEXWALLET_ADMIN_TOKEN_SECRET")
		c.Backoffice.MerchantSecret = os.Getenv("DEXWALLET_MERCHANT_TOKEN_SECRET")
	}
	c.Redis.Password = os.Getenv("DEXWALLET_REDIS_PASSWORD")
	c.RocketMQ.AccessKey = os.Getenv("DEXWALLET_MQ_ACCESS_KEY")
	c.RocketMQ.SecretKey = os.Getenv("DEXWALLET_MQ_SECRET_KEY")
	if c.Auth != nil {
		c.Auth.Secret = os.Getenv("DEXWALLET_AUTH_SECRET")
		c.Auth.BotToken = os.Getenv("DEXWALLET_TELEGRAM_BOT_TOKEN")
		c.Auth.SMTP.Password = os.Getenv("DEXWALLET_SMTP_PASSWORD")
	}
	return c, c.Check()
}
func (c Config) Check() error {
	if err := c.Support.Check(); err != nil {
		return err
	}
	if c.ChainAssets.DepositQuotes != nil && ((c.Environment != "local" && c.Environment != "dev") || c.Mode != service.DevMode) {
		return fmt.Errorf("test deposit quote data requires local/dev environment and dev mode")
	}
	if err := c.ChainAssets.Check(); err != nil {
		return err
	}
	if q := c.ChainAssets.DepositQuotes; q != nil && q.Market != nil && !c.Redis.Enabled {
		return fmt.Errorf("USD market rates require Redis")
	}
	if len(c.ChainAssets.Networks) > 0 && !c.Redis.Enabled {
		return fmt.Errorf("chain asset queries require Redis rate limits")
	}
	for _, origin := range c.CORSOrigins {
		u, err := url.Parse(origin)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || strings.Contains(u.Host, "*") {
			return fmt.Errorf("CORSOrigins must contain explicit HTTPS origins")
		}
	}
	if c.Withdrawal != nil && c.Withdrawal.Treasury != "" {
		enabled, priced, usdcPriced, testUSDTPriced := false, false, false, false
		for _, e := range c.ChainAssets.Networks {
			if e.Network == chainassets.SolanaDevnet && e.URL != "" {
				enabled = true
				if c.Withdrawal.TestUSDTMint != "" && c.Withdrawal.TestUSDTMint != e.TestUSDTContract {
					return fmt.Errorf("withdrawal test USDT mint differs from the Devnet catalog")
				}
			}
		}
		if c.ChainAssets.DepositQuotes != nil {
			for _, r := range c.ChainAssets.DepositQuotes.Assets {
				if r.AssetID == c.Withdrawal.TestUSDTAssetID() {
					testUSDTPriced = true
				}
				if r.AssetID == chainassets.SolanaDevnetUSDC {
					usdcPriced = true
				}
				if r.AssetID == chainassets.SolanaDevnetSOL {
					priced = true
				}
			}
		}
		if c.Withdrawal.TestUSDTMint != "" && !testUSDTPriced {
			return fmt.Errorf("test USDT withdrawals require a rate for the exact configured mint")
		}
		if c.Withdrawal.EnableUSDC && !usdcPriced {
			return fmt.Errorf("USDC withdrawals require a USDC/USD rate")
		}
		if !enabled || !priced {
			return fmt.Errorf("withdrawals require a Devnet endpoint and a SOL/USD rate")
		}
	}
	if c.Withdrawal != nil && c.Withdrawal.TONPreview != nil {
		q := c.ChainAssets.DepositQuotes
		hasNode := slices.ContainsFunc(c.ChainAssets.Networks, func(e chainassets.Endpoint) bool {
			return e.Network == chainassets.TONTestnet && e.URL != ""
		})
		if !hasNode || q == nil || !slices.ContainsFunc(q.Assets, func(r chainassets.DepositQuoteRate) bool { return r.AssetID == chainassets.TONTestnetNative }) {
			return fmt.Errorf("TON withdrawal preview requires a testnet endpoint and TON/USD rate")
		}
		if c.Withdrawal.TONPreview.JettonFeeBudgetNano > 0 {
			pinned := slices.ContainsFunc(c.ChainAssets.Networks, func(e chainassets.Endpoint) bool {
				return e.Network == chainassets.TONTestnet && e.TestUSDTContract == chainassets.TONDepositTestMaster
			})
			priced := slices.ContainsFunc(q.Assets, func(r chainassets.DepositQuoteRate) bool { return r.AssetID == chainassets.TONDepositTestUSDT })
			if !pinned || !priced {
				return fmt.Errorf("TON USDT withdrawal preview requires the verified test master and its USDT/USD rate")
			}
		}

	}
	if c.Withdrawal != nil && c.Withdrawal.NileTRXPreviewTreasury != "" {
		hasNile := slices.ContainsFunc(c.ChainAssets.Networks, func(e chainassets.Endpoint) bool {
			return e.Network == chainassets.TRONNile && e.URL != ""
		})
		quotes := c.ChainAssets.DepositQuotes
		if !hasNile || quotes == nil || !slices.ContainsFunc(quotes.Assets, func(r chainassets.DepositQuoteRate) bool {
			return r.AssetID == chainassets.TRONNileTRX
		}) {
			return fmt.Errorf("Nile TRX withdrawal preview requires a Nile endpoint and TRX/USD rate")
		}
	}
	if c.Withdrawal != nil && c.Withdrawal.NileUSDTEnergyLimitSun > 0 {
		if c.ChainAssets.DepositQuotes == nil || !slices.ContainsFunc(c.ChainAssets.Networks, func(e chainassets.Endpoint) bool {
			return e.Network == chainassets.TRONNile && e.TestUSDTContract == chainassets.NileDepositUSDTContract
		}) || !slices.ContainsFunc(c.ChainAssets.DepositQuotes.Assets, func(q chainassets.DepositQuoteRate) bool { return q.AssetID == chainassets.NileWithdrawalUSDT }) {
			return fmt.Errorf("Nile USDT withdrawals require the verified test contract and a USDT/USD rate")
		}
	}
	if c.Withdrawal != nil && c.Withdrawal.BaseETHPreviewTreasury != "" {
		endpoint, priced, usdcPriced := false, false, false
		for _, e := range c.ChainAssets.Networks {
			if e.Network == chainassets.BaseSepolia && e.URL != "" {
				endpoint = true
			}
		}
		if q := c.ChainAssets.DepositQuotes; q != nil {
			for _, a := range q.Assets {
				if a.AssetID == baseusdc.AssetID {
					usdcPriced = true
				}
				if a.AssetID == chainassets.BaseSepoliaETH {
					priced = true
				}
			}
		}
		if (c.Withdrawal.EnableBaseUSDCPreview || c.Withdrawal.EnableBaseUSDC) && !usdcPriced {
			return fmt.Errorf("Base USDC withdrawal preview requires the USDC/USD rate")
		}
		if !endpoint || !priced {
			return fmt.Errorf("Base ETH withdrawal preview requires a Base Sepolia endpoint and ETH/USD rate")
		}
	}
	if err := c.Withdrawal.Check(c.Environment, c.Mode); err != nil {
		return err
	}
	if err := c.RewardRisk.Check(c.Environment, c.Mode); err != nil {
		return err
	}
	if err := c.Tasks.Check(c.Environment, c.Mode); err != nil {
		return err
	}
	if err := c.Transfer.Check(); err != nil {
		return err
	}
	if c.Transfer.ReceiveSecret != "" {
		secrets := []string{c.IDSecret}
		if c.Auth != nil {
			secrets = append(secrets, c.Auth.Secret)
		}
		if c.Session != nil {
			secrets = append(secrets, c.Session.Secret)
		}
		if c.Backoffice != nil {
			secrets = append(secrets, c.Backoffice.AdminSecret, c.Backoffice.MerchantSecret)
		}
		for _, secret := range secrets {
			if secret == c.Transfer.ReceiveSecret {
				return fmt.Errorf("receive-code secret must be independent")
			}
		}
	}

	if c.TRONReceiptListener != nil {
		if err := c.TRONReceiptListener.Check(); err != nil {
			return err
		}
		if err := c.checkRecoveryNetwork(chainassets.TRONNile, c.TRONReceiptListener.OperationTimeout); err != nil {
			return err
		}
	}
	if c.BaseReceiptListener != nil {
		if err := c.BaseReceiptListener.Check(); err != nil {
			return err
		}
		if err := c.checkRecoveryNetwork(chainassets.BaseSepolia, c.BaseReceiptListener.OperationTimeout); err != nil {
			return err
		}
	}
	if c.SolanaReceiptListener != nil {
		if err := c.SolanaReceiptListener.Check(); err != nil {
			return err
		}
		if err := c.checkRecoveryNetwork(chainassets.SolanaDevnet, c.SolanaReceiptListener.OperationTimeout); err != nil {
			return err
		}
	}
	if c.TONReceiptListener != nil {
		if err := c.TONReceiptListener.Check(); err != nil {
			return err
		}
		if err := c.checkRecoveryNetwork(chainassets.TONTestnet, c.TONReceiptListener.OperationTimeout); err != nil {
			return err
		}
	}
	if c.TRONRecovery != nil {
		if err := c.TRONRecovery.Check(); err != nil {
			return err
		}
		if err := c.checkRecoveryNetwork(chainassets.TRONNile, c.TRONRecovery.OperationTimeout); err != nil {
			return err
		}
	}
	if c.BaseRecovery != nil {
		if err := c.BaseRecovery.Check(); err != nil {
			return err
		}
		if err := c.checkRecoveryNetwork(chainassets.BaseSepolia, c.BaseRecovery.OperationTimeout); err != nil {
			return err
		}
	}
	if c.SolanaRecovery != nil {
		if err := c.SolanaRecovery.Check(); err != nil {
			return err
		}
		if err := c.checkRecoveryNetwork(chainassets.SolanaDevnet, c.SolanaRecovery.OperationTimeout); err != nil {
			return err
		}
	}
	if c.TONRecovery != nil {
		if err := c.TONRecovery.Check(); err != nil {
			return err
		}
		if (c.Environment != "local" && c.Environment != "dev") || c.Mode != service.DevMode {
			return fmt.Errorf("TON recovery currently requires local/dev environment and dev mode")
		}
		if c.TONRecovery.OperationTimeout > c.ShutdownTimeout {
			return fmt.Errorf("TON recovery operation timeout exceeds shutdown drain budget")
		}
		w, _ := c.TONRecovery.Wallet()
		found := false
		for _, e := range c.ChainAssets.Networks {
			if e.Network == chainassets.TONTestnet {
				found = true
				if w.JettonMaster != "" && e.TestUSDTContract != w.JettonMaster {
					return fmt.Errorf("TON recovery test USDT must use the same canonical raw master as the endpoint asset identity")
				}
			}
		}
		if !found {
			return fmt.Errorf("TON recovery requires a configured TON testnet endpoint")
		}
	}
	if c.Background != nil {
		if err := c.Background.Check(); err != nil {
			return err
		}
		if !c.RocketMQ.Enabled || c.Background.OperationTimeout > c.ShutdownTimeout {
			return fmt.Errorf("background requires RocketMQ and an operation timeout within the shutdown drain budget")
		}
	}
	if c.Backoffice != nil {
		if err := c.Backoffice.Check(); err != nil {
			return err
		}
		if c.Auth == nil || !c.Redis.Enabled {
			return fmt.Errorf("backoffice requires Auth and Redis")
		}
		if c.Backoffice.WebhookTestURL != "" && (c.Environment != "local" || c.Mode != service.DevMode || c.Backoffice.WebhookSeed == "") {
			return fmt.Errorf("webhook test receiver requires local development and a signing key")
		}
		if seed := c.Backoffice.WebhookSeed; seed != "" {
			for _, other := range []string{c.IDSecret, c.Auth.Secret, c.Backoffice.AdminSecret, c.Backoffice.MerchantSecret, c.Transfer.ReceiveSecret} {
				if seed == other {
					return fmt.Errorf("merchant webhook signing key must be independent")
				}
			}
			if c.Session != nil && c.Session.Secret == seed {
				return fmt.Errorf("merchant webhook signing key must be independent")
			}
		}
		for _, secret := range []string{c.Backoffice.AdminSecret, c.Backoffice.MerchantSecret} {
			if secret == c.Auth.Secret || (c.Session != nil && secret == c.Session.Secret) {
				return fmt.Errorf("backoffice token secrets must be independent of product/auth secrets")
			}
		}
	}
	if c.Session != nil {
		if err := c.Session.Check(); err != nil {
			return err
		}
		if c.Auth == nil {
			return fmt.Errorf("product sessions require authentication configuration")
		}
		if c.Session.Secret == c.Auth.Secret {
			return fmt.Errorf("token and authentication secrets must differ")
		}
	}
	if c.Auth != nil {
		if c.Auth.TelegramDevelopment && (c.Environment != "local" || c.Mode != service.DevMode) {
			return fmt.Errorf("TelegramDevelopment requires Environment=local and Mode=dev")
		}
		if err := c.Auth.Check(); err != nil {
			return fmt.Errorf("auth config: %w", err)
		}
		if !c.Redis.Enabled {
			return fmt.Errorf("authentication requires Redis rate limits")
		}
		if c.Auth.EmailEnabled {
			if _, err := auth.NewSMTPMailer(c.Auth.SMTP); err != nil {
				return err
			}
		}
	}
	if _, err := idcodec.New(c.IDSecret, idcodec.User); err != nil {
		return fmt.Errorf("DEXWALLET_ID_SECRET: %w", err)
	}
	if c.Name == "" || !regexp.MustCompile(`^[a-z][a-z0-9_]*$`).MatchString(c.Environment) {
		return fmt.Errorf("Name and valid Environment are required")
	}
	if c.Host == "" || c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("invalid HTTP address")
	}
	if c.Timeout <= 0 || c.Timeout > int64((1<<63-1)/time.Millisecond) || c.DependencyTimeout <= 0 || c.DependencyTimeout > c.RequestDuration() || c.ProbeTimeout <= 0 || c.ProbeInterval <= 0 || c.ProbeFreshness < c.ProbeInterval+c.ProbeTimeout || c.ShutdownTimeout < c.RequestDuration() {
		return fmt.Errorf("invalid timeout budgets")
	}
	if c.Telemetry.Disabled || !c.Middlewares.Trace || !c.Middlewares.Timeout || !c.Middlewares.Recover || !c.Middlewares.MaxBytes || !c.Middlewares.MaxConns {
		return fmt.Errorf("JSON API requires trace, timeout, recovery and resource limits")
	}
	if len(c.TraceIgnorePaths) != 0 || c.Middlewares.Gunzip {
		return fmt.Errorf("JSON API requires trace IDs on every path and does not enable compressed requests")
	}
	if c.Middlewares.Breaker || c.Middlewares.Shedding {
		return fmt.Errorf("native breaker and shedding responses do not implement the JSON error contract; keep them disabled")
	}
	if c.Shutdown.WaitTime < c.Shutdown.WrapUpTime+c.ShutdownTimeout+c.DependencyTimeout || c.Shutdown.WrapUpTime <= 0 {
		return fmt.Errorf("process shutdown budget must exceed request drain and dependency cleanup")
	}
	if c.MaxConns < 1 || c.MaxBytes < 1 || c.MySQL.MaxOpen < 1 || c.MySQL.MaxIdle < 0 || c.MySQL.MaxIdle > c.MySQL.MaxOpen {
		return fmt.Errorf("invalid resource limits")
	}
	dsn, err := mysql.ParseDSN(c.MySQL.DSN)
	if err != nil || dsn.DBName == "" || dsn.User == "" {
		return fmt.Errorf("DEXWALLET_MYSQL_DSN must specify a valid user and database")
	}
	if c.Environment == beta.Environment {
		if c.Mode != service.ProMode || dsn.Net != "tcp" || dsn.Addr != beta.MySQLAddress || dsn.DBName != beta.Database || dsn.User != beta.AppUser {
			return fmt.Errorf("beta requires the dedicated wallet database and pro mode")
		}
		if c.Backoffice != nil || c.Withdrawal != nil || c.Background != nil || len(c.CORSOrigins) != 0 ||
			c.Auth == nil || !c.Auth.TelegramEnabled || c.Auth.EmailEnabled || !strings.HasPrefix(c.Auth.BotToken, beta.SigningPrefix) {
			return fmt.Errorf("beta is limited to isolated web accounts and simulated funds")
		}
	}
	if dsn.MultiStatements {
		return fmt.Errorf("application DSN must not enable multiStatements")
	}
	if c.Redis.Required && !c.Redis.Enabled || c.RocketMQ.Required && !c.RocketMQ.Enabled {
		return fmt.Errorf("required dependency cannot be disabled")
	}
	if c.Redis.DB < 0 {
		return fmt.Errorf("invalid Redis DB")
	}
	if c.Redis.Enabled {
		if _, _, err := net.SplitHostPort(c.Redis.Address); err != nil {
			return fmt.Errorf("invalid Redis address")
		}
	}
	if c.RocketMQ.Enabled {
		if len(c.RocketMQ.NameServers) == 0 {
			return fmt.Errorf("RocketMQ NameServers required")
		}
		for _, a := range append(append([]string{}, c.RocketMQ.NameServers...), c.RocketMQ.BrokerAddress) {
			if _, _, err := net.SplitHostPort(a); err != nil {
				return fmt.Errorf("invalid RocketMQ address")
			}
		}
		if (c.RocketMQ.AccessKey == "") != (c.RocketMQ.SecretKey == "") {
			return fmt.Errorf("both RocketMQ credentials are required together")
		}
	}
	return nil
}
func (c Config) Namespace() string { return "dexwallet_" + c.Environment }

// RestConf.Timeout uses milliseconds; application budgets use time.Duration.
func (c Config) RequestDuration() time.Duration { return time.Duration(c.Timeout) * time.Millisecond }

func (c Config) checkRecoveryNetwork(network string, operationTimeout time.Duration) error {
	if (c.Environment != "local" && c.Environment != "dev") || c.Mode != service.DevMode {
		return fmt.Errorf("%s recovery requires local/dev environment and dev mode", network)
	}
	if operationTimeout > c.ShutdownTimeout {
		return fmt.Errorf("%s recovery operation timeout exceeds shutdown drain budget", network)
	}
	if !slices.ContainsFunc(c.ChainAssets.Networks, func(e chainassets.Endpoint) bool { return e.Network == network }) {
		return fmt.Errorf("%s recovery requires a configured endpoint", network)
	}
	return nil
}
