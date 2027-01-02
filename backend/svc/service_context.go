package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/background"
	"github.com/0xabcd-k/DexWallet/backend/config"
	"github.com/0xabcd-k/DexWallet/backend/health"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/internal/beta"
	accountlogic "github.com/0xabcd-k/DexWallet/backend/logic/account"
	authlogic "github.com/0xabcd-k/DexWallet/backend/logic/auth"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	drawlogic "github.com/0xabcd-k/DexWallet/backend/logic/draw"
	"github.com/0xabcd-k/DexWallet/backend/logic/marketdata"
	rewardtransfer "github.com/0xabcd-k/DexWallet/backend/logic/rewardtransfer"
	tasklogic "github.com/0xabcd-k/DexWallet/backend/logic/task"
	transferlogic "github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	userlogic "github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	accountmodel "github.com/0xabcd-k/DexWallet/backend/model/account"
	usermodel "github.com/0xabcd-k/DexWallet/backend/model/user"
	"github.com/0xabcd-k/DexWallet/backend/session"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	rocketmq "github.com/apache/rocketmq-client-go/v2"
	"github.com/apache/rocketmq-client-go/v2/admin"
	"github.com/apache/rocketmq-client-go/v2/primitive"
	"github.com/apache/rocketmq-client-go/v2/producer"
	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
	"github.com/zeromicro/go-zero/rest"
)

const (
	MySQLDependency = "mysql"
	RedisDependency = "redis"
	MQDependency    = "rocketmq"
)

// ServiceContext owns shared clients and health checks. API handlers and future
// background services receive the same instance; only main closes it.
type ServiceContext struct {
	BaseDepositOrders     *deposit.BaseOrders
	TonDepositOrders      *deposit.TonOrders
	TronDepositOrders     *deposit.TronOrders
	SolDepositOrders      *deposit.SolOrders
	DepositConfirmations  *deposit.Confirmations
	TRONListener          *chainreceipt.ListenerRuntime
	BaseListener          *chainreceipt.ListenerRuntime
	SolanaListener        *chainreceipt.ListenerRuntime
	TONListener           *chainreceipt.TONListenerRuntime
	TRONRecovery          *chainsend.RecoveryRuntime
	BaseRecovery          *chainsend.RecoveryRuntime
	SolanaRecovery        *chainsend.RecoveryRuntime
	TONRecovery           *chainsend.RecoveryRuntime
	TONSendIntents        *chainsend.Store
	ReceiveAttribution    *chainreceipt.Attribution
	ChainReceipts         *chainreceipt.Service
	BaseReceipts          *chainreceipt.BaseService
	TRONReceipts          *chainreceipt.TRONService
	TONReceipts           *chainreceipt.TONService
	ChainAssets           *chainassets.Service
	MarketRates           *marketdata.Store
	ReceiveCodes          *transferlogic.Codes
	Config                config.Config
	Background            *background.Runtime
	Backoffice            *backoffice.Service
	BackofficeTransport   rest.Middleware
	AdminAuth             rest.Middleware
	MerchantAuth          rest.Middleware
	MerchantRequestAuth   rest.Middleware
	UserIdx               *idcodec.Codec
	SupportReplies        usermodel.SupportReplyCursorModel
	Users                 *userlogic.Service
	Accounts              *accountlogic.Service
	Transfers             *transferlogic.Service
	Withdrawals           *withdrawal.Service
	RewardTransfers       *rewardtransfer.Service
	Draws                 *drawlogic.Service
	Tasks                 *tasklogic.Service
	Auth                  *authlogic.Service
	Tokens                *session.Tokens
	AuthTransport         rest.Middleware
	AppChain              rest.Middleware
	UserAuth              rest.Middleware
	ModelUser             usermodel.UserModel
	ModelUserAccount      accountmodel.UserAccountModel
	ModelEmailIdentity    usermodel.EmailIdentityModel
	ModelTelegramIdentity usermodel.TelegramIdentityModel
	Health                *health.Monitor
	DB                    *sql.DB
	Tx                    *transaction.Runner
	Redis                 *redis.Client
	Producer              rocketmq.Producer
	mqAdmin               admin.Admin
	Namespace             string
	checks                []health.Check
	stopWebhooks          context.CancelFunc
	webhooksDone          chan struct{}
	stopMerchantExpiry    context.CancelFunc
	merchantExpiryDone    chan struct{}
	stopProbe             context.CancelFunc
	probeDone             chan struct{}
	once                  sync.Once
	closeErr              error
}

// NewServiceContext initializes clients and health checks. Failed startup closes
// already-created resources; successful startup transfers ownership to the caller.
func NewServiceContext(ctx context.Context, c config.Config) (d *ServiceContext, err error) {
	if err = c.Check(); err != nil {
		return nil, err
	}
	d = &ServiceContext{Config: c, Namespace: c.Namespace()}
	d.UserIdx, err = idcodec.New(c.IDSecret, idcodec.User)
	if err != nil {
		return nil, err
	}
	if c.Session != nil {
		d.Tokens, err = session.New(*c.Session, c.Namespace(), d.UserIdx)
		if err != nil {
			return nil, err
		}
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, d.Close())
			d = nil
		}
	}()
	cfg, _ := mysql.ParseDSN(c.MySQL.DSN)
	cfg.Timeout = c.DependencyTimeout
	cfg.ReadTimeout = c.DependencyTimeout
	cfg.WriteTimeout = c.DependencyTimeout
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["time_zone"] = "'+00:00'"
	d.DB, err = sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return d, fmt.Errorf("mysql open: %w", err)
	}
	d.DB.SetMaxOpenConns(c.MySQL.MaxOpen)
	d.DB.SetMaxIdleConns(c.MySQL.MaxIdle)
	d.DB.SetConnMaxLifetime(5 * time.Minute)
	call, cancel := context.WithTimeout(ctx, c.DependencyTimeout)
	defer cancel()
	if err = d.DB.PingContext(call); err != nil {
		return d, fmt.Errorf("mysql startup: %w", err)
	}
	d.Tx = transaction.New(d.DB)
	conn := sqlx.NewSqlConnFromDB(d.DB)
	d.SupportReplies = usermodel.NewSupportReplyCursorModel(conn)
	d.ModelUser = usermodel.NewUserModel(conn)
	d.ModelUserAccount = accountmodel.NewUserAccountModel(conn)
	d.Accounts = accountlogic.New(d.ModelUserAccount)
	d.Transfers = transferlogic.New(conn, d.Tx, d.Accounts)
	d.RewardTransfers = rewardtransfer.New(conn, d.Tx, d.Accounts, c.RewardRisk.Assessor())
	// Candidate prize versions are limited to simulated environments until release review.
	d.Draws = drawlogic.New(conn, d.Tx, d.Accounts, beta.AllowsSimulation(c.Environment, c.Mode))
	var membership tasklogic.Membership
	if c.Tasks.Mode == tasklogic.ModeMock {
		membership, err = tasklogic.NewMock(c.Tasks.Fixtures)
		if err != nil {
			return d, err
		}
	}
	d.Tasks = tasklogic.NewWithRewards(conn, membership, d.Tx, d.Accounts)
	d.ReceiveCodes, err = transferlogic.NewCodes(c.Transfer, c.Environment)
	if err != nil {
		return d, err
	}
	d.ModelEmailIdentity = usermodel.NewEmailIdentityModel(conn)
	d.ModelTelegramIdentity = usermodel.NewTelegramIdentityModel(conn)
	d.checks = append(d.checks, health.Check{Name: MySQLDependency, Required: true, Run: d.DB.PingContext})
	if c.Redis.Enabled {
		d.Redis = redis.NewClient(&redis.Options{Addr: c.Redis.Address, Password: c.Redis.Password, DB: c.Redis.DB, DialTimeout: c.DependencyTimeout, ReadTimeout: c.DependencyTimeout, WriteTimeout: c.DependencyTimeout, ContextTimeoutEnabled: true, MaxRetries: -1})
		d.ModelUser = usermodel.NewUserModelWithCache(conn, usermodel.NewUserCache(d.Redis, d.Namespace))
		d.checks = append(d.checks, health.Check{Name: RedisDependency, Required: c.Redis.Required, Run: func(ctx context.Context) error { return d.Redis.Ping(ctx).Err() }})
	}
	var chainLimiter chainassets.Limiter
	if d.Redis != nil {
		chainLimiter = chainassets.NewRedisLimiter(d.Redis, d.Namespace, c.ChainAssets.PerUserPerMinute)
	}
	// Keep confirmed quotes readable when operators disable new offers.
	var quoteCache *redis.Client
	if c.ChainAssets.DepositQuotes != nil {
		quoteCache = d.Redis
	}
	d.DepositConfirmations = deposit.NewConfirmations(conn, quoteCache, d.Namespace)
	var rates chainassets.MarketRateReader
	if q := c.ChainAssets.DepositQuotes; q != nil && q.Market != nil {
		d.MarketRates = marketdata.NewStore(d.Redis, d.Namespace)
		rates = d.MarketRates
	}
	d.ChainAssets, err = chainassets.NewWithMarketRates(c.ChainAssets, chainLimiter, rates)
	if err != nil {
		return d, err
	}
	d.ReceiveAttribution = chainreceipt.NewAttribution(conn, d.ChainAssets.Catalog())
	d.ChainReceipts = chainreceipt.New(conn, d.Tx, d.ChainAssets)
	d.BaseReceipts = chainreceipt.NewBase(conn, d.Tx, d.ChainAssets)
	d.TRONReceipts = chainreceipt.NewTRON(conn, d.Tx, d.ChainAssets)
	d.TONReceipts = chainreceipt.NewTON(conn, d.Tx, d.ChainAssets)
	d.TONSendIntents = chainsend.NewStore(conn, d.Tx)
	d.Users = userlogic.New(d.ModelUser, d.ModelEmailIdentity, d.ModelTelegramIdentity, d.Tx, c.Transfer.DefaultLimitPlanID)
	d.Withdrawals = withdrawal.New(conn, d.Tx, d.Users, d.Accounts, d.ChainAssets, c.Withdrawal)
	d.TonDepositOrders = deposit.NewTonOrders(conn, d.DepositConfirmations, d.Users, d.Tx, d.ChainAssets, d.Accounts)
	d.TronDepositOrders = deposit.NewTronOrders(conn, d.DepositConfirmations, d.Users, d.Tx, d.ChainAssets)
	d.BaseDepositOrders = deposit.NewBaseOrders(conn, d.DepositConfirmations, d.Users, d.Tx, d.ChainAssets, d.Accounts)
	d.SolDepositOrders = deposit.NewSolOrders(conn, d.DepositConfirmations, d.Users, d.Tx, d.ChainAssets, d.Accounts)
	var sender authlogic.Mailer
	if c.Auth != nil {
		if c.Auth.EmailEnabled {
			sender, err = authlogic.NewSMTPMailer(c.Auth.SMTP)
			if err != nil {
				return d, err
			}
		}
		d.Auth, err = authlogic.New(*c.Auth, d.Users, authlogic.NewProofs(d.Redis, d.Namespace, c.Auth.Secret), sender, authlogic.NewRedisLimiter(d.Redis, d.Namespace, *c.Auth))
		if err != nil {
			return d, err
		}
	}
	if c.Backoffice != nil {
		office := *c.Backoffice
		office.SetDevnetTestUSDTAssets(d.ChainAssets.MerchantTestUSDTAssetID(), d.ChainAssets.SolanaTestUSDTWithdrawalAssetID())
		d.Backoffice, err = backoffice.New(office, *c.Auth, conn, d.Tx, d.Users, d.UserIdx, d.Redis, d.Namespace, c.IDSecret, sender, d.Accounts, c.Environment == "local" && c.Mode == "dev")
		if err != nil {
			return d, err
		}
	}
	if c.RocketMQ.Enabled {
		setupMQLogging()
		credentials := primitive.Credentials{AccessKey: c.RocketMQ.AccessKey, SecretKey: c.RocketMQ.SecretKey}
		d.Producer, err = rocketmq.NewProducer(producer.WithNameServer(primitive.NamesrvAddr(c.RocketMQ.NameServers)), producer.WithGroupName(d.Namespace+"_api"), producer.WithInstanceName(d.Namespace+"_api"), producer.WithCredentials(credentials), producer.WithRetry(0), producer.WithSendMsgTimeout(c.DependencyTimeout))
		if err != nil {
			return d, fmt.Errorf("rocketmq configure: %w", err)
		}
		if err = d.Producer.Start(); err != nil {
			return d, fmt.Errorf("rocketmq start: %w", err)
		}
		d.mqAdmin, err = admin.NewAdmin(admin.WithResolver(primitive.NewPassthroughResolver(c.RocketMQ.NameServers)), admin.WithCredentials(credentials))
		if err != nil {
			return d, fmt.Errorf("rocketmq diagnostics: %w", err)
		}
		d.checks = append(d.checks, health.Check{Name: MQDependency, Required: c.RocketMQ.Required, Run: func(ctx context.Context) error {
			// Read-only nameserver protocol check plus broker transport check, NOT a delivery guarantee.
			if _, err := d.mqAdmin.FetchAllTopicList(ctx); err != nil {
				return fmt.Errorf("nameserver: %w", err)
			}
			conn, err := (&net.Dialer{Timeout: c.ProbeTimeout}).DialContext(ctx, "tcp", c.RocketMQ.BrokerAddress)
			if err != nil {
				return fmt.Errorf("broker transport: %w", err)
			}
			return conn.Close()
		}})
	}
	if err = d.startHealth(ctx); err != nil {
		return d, err
	}
	return d, nil
}
func (d *ServiceContext) RedisKey(parts ...string) string {
	return d.Namespace + ":" + strings.Join(parts, ":")
}

// Close runs after HTTP/background work has drained. Stop probes before closing
// clients, including when startup failed partway through initialization.
func (d *ServiceContext) Close() error {
	d.once.Do(func() {
		d.StopBackground()
		ctx, cancel := context.WithTimeout(context.Background(), d.Config.ShutdownTimeout)
		err := d.WaitBackground(ctx)
		cancel()
		if err != nil {
			d.closeErr = fmt.Errorf("background did not drain; dependencies retained until process exit: %w", err)
			return
		}
		if d.ChainAssets != nil {
			d.ChainAssets.Close()
		}
		if d.Health != nil {
			d.Health.Stop()
		}
		if d.stopProbe != nil {
			d.stopProbe()
			<-d.probeDone
		}
		if d.Producer != nil {
			d.closeErr = errors.Join(d.closeErr, d.Producer.Shutdown())
		}
		if d.mqAdmin != nil {
			d.closeErr = errors.Join(d.closeErr, d.mqAdmin.Close())
		}
		if d.Redis != nil {
			d.closeErr = errors.Join(d.closeErr, d.Redis.Close())
		}
		if d.DB != nil {
			d.closeErr = errors.Join(d.closeErr, d.DB.Close())
		}
	})
	return d.closeErr
}
