package backoffice

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	auth "github.com/0xabcd-k/DexWallet/backend/logic/auth"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	userlogic "github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	usermodel "github.com/0xabcd-k/DexWallet/backend/model/user"
	"github.com/0xabcd-k/DexWallet/backend/readcache"
	"github.com/0xabcd-k/DexWallet/backend/session"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
	"golang.org/x/crypto/bcrypt"
)

const (
	ActionLogin      = "login"
	ActionCode       = "send_code"
	ActionCreate     = "create_account"
	ActionPassword   = "change_password"
	ActionReset      = "reset_password"
	ActionStatus     = "change_status"
	ResultSuccess    = "success"
	ResultFailure    = "failure"
	ResultUnknown    = "unknown"
	PasswordMinBytes = 12
	PasswordMaxBytes = 72
)

type Config struct {
	CheckoutReturnTargets            []CheckoutReturnTarget           `json:",optional"`
	TONSettlementPreview             *chainassets.TONWithdrawalConfig `json:",optional"`
	TONUSDTSettlements               bool                             `json:",optional"`
	TONSettlements                   bool                             `json:",optional"`
	NileSettlementTreasury           string                           `json:",optional"`
	NileUSDTSettlements              bool                             `json:",optional"`
	NileTreasuryUSDTEnergyLimitSun   int64                            `json:",optional"`
	NileSettlementUSDTEnergyLimitSun int64                            `json:",optional"`
	NileTRXSettlements               bool                             `json:",optional"`

	UnderpaymentRefundAssets        []string `json:",optional"`
	TONTestnetTONUnappliedRefunds   bool     `json:",optional"`
	TONTestnetUSDTUnappliedRefunds  bool     `json:",optional"`
	BaseSepoliaETHUnappliedRefunds  bool     `json:",optional"`
	BaseSepoliaUSDCUnappliedRefunds bool     `json:",optional"`

	BaseSepoliaSettlementTreasury  string `json:",optional"`
	BaseSepoliaUSDCSettlements     bool   `json:",optional"`
	BaseSepoliaETHSettlements      bool   `json:",optional"`
	DevnetSettlementTreasury       string `json:",optional"`
	DevnetSOLSettlementReview      bool   `json:",optional"`
	DevnetTestUSDTSettlements      bool   `json:",optional"`
	surplusTestUSDTAsset           string
	settlementTestUSDTAsset        string
	DevnetUSDCSettlements          bool   `json:",optional"`
	DevnetSOLSettlements           bool   `json:",optional"`
	TONTestnetCombinedUSDTRefunds  bool   `json:",optional"`
	TONTestnetCombinedRefunds      bool   `json:",optional"`
	TONTestnetShortfalls           bool   `json:",optional"`
	TONTestnetUSDTShortfalls       bool   `json:",optional"`
	BaseSepoliaETHShortfalls       bool   `json:",optional"`
	BaseSepoliaUSDCShortfalls      bool   `json:",optional"`
	DevnetUSDCShortfalls           bool   `json:",optional"`
	DevnetTestUSDTShortfalls       bool   `json:",optional"`
	DevnetSOLShortfalls            bool   `json:",optional"`
	DevnetSOLUnappliedRefunds      bool   `json:",optional"`
	DevnetUSDCUnappliedRefunds     bool   `json:",optional"`
	DevnetTestUSDTUnappliedRefunds bool   `json:",optional"`
	TONTestnetUSDTSurplus          bool   `json:",optional"`
	TONTestnetUSDTRefunds          bool   `json:",optional"`
	TONTestnetRefunds              bool   `json:",optional"`
	BaseSepoliaCombinedETHRefunds  bool   `json:",optional"`
	BaseSepoliaCombinedUSDCRefunds bool   `json:",optional"`
	BaseSepoliaUSDCRefunds         bool   `json:",optional"`
	DevnetCombinedTestUSDTRefunds  bool   `json:",optional"`
	DevnetCombinedUSDCRefunds      bool   `json:",optional"`
	DevnetCombinedSOLRefunds       bool   `json:",optional"`
	DevnetTestUSDTRefunds          bool   `json:",optional"`
	WebhookSeed                    string `json:",optional"`
	WebhookTestURL                 string `json:",optional"`
	AdminSecret                    string `json:",optional"`
	MerchantSecret                 string `json:",optional"`
}

// SetDevnetTestUSDTAssets binds the two independently enabled routes at startup.
// Both IDs come from the chain configuration, never from backoffice YAML.
func (c *Config) SetDevnetTestUSDTAssets(merchant, withdrawal string) {
	c.surplusTestUSDTAsset, c.settlementTestUSDTAsset = merchant, withdrawal
}

func (c Config) Check() error {
	if len(c.AdminSecret) < 32 || len(c.MerchantSecret) < 32 || c.AdminSecret == c.MerchantSecret {
		return errors.New("independent admin and merchant token secrets of at least 32 bytes required")
	}
	return nil
}

type Actor struct {
	Realm       Realm
	ID, Version int64
	TraceID     string
}
type Authorization struct {
	Actor   Actor
	Account *Account
	Renewal string
}
type authKey struct{}

func WithAuthorization(ctx context.Context, a Authorization) context.Context {
	return context.WithValue(ctx, authKey{}, a)
}
func Authorized(ctx context.Context) (Authorization, error) {
	a, ok := ctx.Value(authKey{}).(Authorization)
	if !ok {
		return a, session.ErrInvalid
	}
	return a, nil
}

type Service struct {
	nileUSDTSettlements              bool
	nileTreasuryUSDTEnergyLimitSun   int64
	nileSettlementUSDTEnergyLimitSun int64
	tonSettlementPreview             chainassets.TONWithdrawalConfig
	tonUSDTSettlements               bool
	tonSettlements                   bool
	nileSettlementTreasury           string
	nileTRXSettlements               bool

	baseSettlementTreasury  string
	baseUSDCSettlements     bool
	baseETHSettlements      bool
	checkoutTargets         map[int64][]string
	webhook                 *webhookSender
	accounts                *account.Service
	settlementTreasury      string
	settlementReview        bool
	settlementApplications  bool
	usdcSettlements         bool
	testUSDTSettlements     bool
	surplusTestUSDTAsset    string
	settlementTestUSDTAsset string
	localPaymentsEnabled    bool
	tonShortfalls           bool
	tonUSDTShortfalls       bool
	baseETHShortfalls       bool
	baseUSDCShortfalls      bool
	solShortfalls           bool
	usdcShortfalls          bool
	usdtShortfalls          bool
	shortRefundAssets       []string
	solUnappliedRefunds     bool
	tonWholeRefunds         bool
	tonUSDTWholeRefunds     bool
	baseETHWholeRefunds     bool
	baseUSDCWholeRefunds    bool
	usdcUnappliedRefunds    bool
	usdtUnappliedRefunds    bool
	tonUSDTSurplus          bool
	tonUSDTRefunds          bool
	tonRefunds              bool
	combinedTONUSDTRefunds  bool
	combinedTONRefunds      bool
	combinedBaseETHRefunds  bool
	combinedBaseUSDCRefunds bool
	baseUSDCRefunds         bool
	combinedTestUSDTRefunds bool
	combinedUSDCRefunds     bool
	combinedSOLRefunds      bool
	testUSDTRefunds         bool
	merchantAudience        string
	requestNonces           *redis.Client
	store                   *store
	tx                      *transaction.Runner
	users                   *userlogic.Service
	UserIdx                 *idcodec.Codec
	codecs                  map[Realm]*idcodec.Codec
	tokens                  map[Realm]*session.Tokens
	mail                    auth.Mailer
	limits                  map[Realm]auth.Limiter
	proofs                  *auth.Proofs
	dummy                   []byte
}

func New(c Config, cfg auth.Config, conn sqlx.SqlConn, tx *transaction.Runner, users *userlogic.Service, userIdx *idcodec.Codec, client *redis.Client, namespace, idSecret string, mail auth.Mailer, accounts *account.Service, localPaymentsEnabled bool) (*Service, error) {
	if err := c.Check(); err != nil {
		return nil, err
	}
	if client == nil || tx == nil {
		return nil, auth.ErrUnavailable
	}
	s := &Service{accounts: accounts, localPaymentsEnabled: localPaymentsEnabled,
		surplusTestUSDTAsset:    c.surplusTestUSDTAsset,
		tonShortfalls:           localPaymentsEnabled && c.TONTestnetShortfalls,
		tonUSDTShortfalls:       localPaymentsEnabled && c.TONTestnetUSDTShortfalls,
		baseETHShortfalls:       localPaymentsEnabled && c.BaseSepoliaETHShortfalls,
		baseUSDCShortfalls:      localPaymentsEnabled && c.BaseSepoliaUSDCShortfalls,
		usdcShortfalls:          localPaymentsEnabled && c.DevnetUSDCShortfalls,
		usdtShortfalls:          localPaymentsEnabled && c.DevnetTestUSDTShortfalls,
		solShortfalls:           localPaymentsEnabled && c.DevnetSOLShortfalls,
		shortRefundAssets:       slices.Clone(c.UnderpaymentRefundAssets),
		solUnappliedRefunds:     localPaymentsEnabled && c.DevnetSOLUnappliedRefunds,
		tonWholeRefunds:         localPaymentsEnabled && c.TONTestnetTONUnappliedRefunds,
		tonUSDTWholeRefunds:     localPaymentsEnabled && c.TONTestnetUSDTUnappliedRefunds,
		baseETHWholeRefunds:     localPaymentsEnabled && c.BaseSepoliaETHUnappliedRefunds,
		baseUSDCWholeRefunds:    localPaymentsEnabled && c.BaseSepoliaUSDCUnappliedRefunds,
		usdcUnappliedRefunds:    localPaymentsEnabled && c.DevnetUSDCUnappliedRefunds,
		usdtUnappliedRefunds:    localPaymentsEnabled && c.DevnetTestUSDTUnappliedRefunds,
		tonUSDTSurplus:          localPaymentsEnabled && c.TONTestnetUSDTSurplus,
		tonUSDTRefunds:          localPaymentsEnabled && c.TONTestnetUSDTRefunds,
		combinedTONUSDTRefunds:  localPaymentsEnabled && c.TONTestnetCombinedUSDTRefunds,
		combinedTONRefunds:      localPaymentsEnabled && c.TONTestnetCombinedRefunds,
		tonRefunds:              localPaymentsEnabled && c.TONTestnetRefunds,
		combinedBaseETHRefunds:  localPaymentsEnabled && c.BaseSepoliaCombinedETHRefunds,
		combinedBaseUSDCRefunds: localPaymentsEnabled && c.BaseSepoliaCombinedUSDCRefunds,
		baseUSDCRefunds:         localPaymentsEnabled && c.BaseSepoliaUSDCRefunds,
		combinedTestUSDTRefunds: localPaymentsEnabled && c.DevnetCombinedTestUSDTRefunds,
		combinedUSDCRefunds:     localPaymentsEnabled && c.DevnetCombinedUSDCRefunds,
		combinedSOLRefunds:      localPaymentsEnabled && c.DevnetCombinedSOLRefunds,
		testUSDTRefunds:         localPaymentsEnabled && c.DevnetTestUSDTRefunds,
		merchantAudience:        namespace + ":merchant_api", requestNonces: client, store: &store{conn: conn, cache: readcache.New[Account](client), prefix: namespace + accountCachePrefix}, tx: tx, users: users, UserIdx: userIdx, codecs: map[Realm]*idcodec.Codec{}, tokens: map[Realm]*session.Tokens{}, mail: mail, limits: map[Realm]auth.Limiter{}, proofs: auth.NewProofs(client, namespace, cfg.Secret)}
	if localPaymentsEnabled && c.TONSettlementPreview != nil {
		cfg := *c.TONSettlementPreview
		if err := cfg.Check(); err != nil {
			return nil, err
		}
		treasury, err := cfg.TreasuryAddress()
		if err != nil {
			return nil, err
		}
		cfg.Treasury = treasury
		if c.TONUSDTSettlements && cfg.JettonFeeBudgetNano <= 0 {
			return nil, fmt.Errorf("TON USDT settlement requires a positive Jetton fee budget")
		}
		s.tonSettlementPreview, s.tonSettlements = cfg, c.TONSettlements
		s.tonUSDTSettlements = c.TONUSDTSettlements
	}
	if localPaymentsEnabled && c.NileSettlementTreasury != "" {
		if _, err := tronnative.AddressBytes(c.NileSettlementTreasury); err != nil {
			return nil, fmt.Errorf("invalid Nile settlement treasury: %w", err)
		}
		if c.NileSettlementUSDTEnergyLimitSun < 0 || c.NileUSDTSettlements && c.NileSettlementUSDTEnergyLimitSun == 0 {
			return nil, errors.New("Nile test USDT settlement requires a positive Energy fee limit")
		}
		s.nileSettlementTreasury, s.nileTRXSettlements = c.NileSettlementTreasury, c.NileTRXSettlements
		s.nileUSDTSettlements, s.nileSettlementUSDTEnergyLimitSun = c.NileUSDTSettlements, c.NileSettlementUSDTEnergyLimitSun
	}
	if localPaymentsEnabled {
		if c.NileTreasuryUSDTEnergyLimitSun < 0 {
			return nil, errors.New("Nile treasury Energy limit cannot be negative")
		}
		s.nileTreasuryUSDTEnergyLimitSun = c.NileTreasuryUSDTEnergyLimitSun
	}
	if localPaymentsEnabled && c.BaseSepoliaSettlementTreasury != "" {
		if err := chainassets.CheckBaseWithdrawalTreasury(c.BaseSepoliaSettlementTreasury); err != nil {
			return nil, err
		}
		s.baseSettlementTreasury, _ = chainassets.NormalizeBaseAddress(c.BaseSepoliaSettlementTreasury)
		s.baseETHSettlements = c.BaseSepoliaETHSettlements
		s.baseUSDCSettlements = c.BaseSepoliaUSDCSettlements
	}
	if localPaymentsEnabled && c.DevnetSettlementTreasury != "" {
		if err := chainassets.CheckSolWithdrawalTreasury(c.DevnetSettlementTreasury); err != nil {
			return nil, err
		}
		s.settlementTreasury = c.DevnetSettlementTreasury
		s.settlementApplications = c.DevnetSOLSettlements
		s.settlementReview = c.DevnetSOLSettlements && c.DevnetSOLSettlementReview
		s.usdcSettlements = s.settlementReview && c.DevnetUSDCSettlements
		s.settlementTestUSDTAsset = c.settlementTestUSDTAsset
		s.testUSDTSettlements = s.settlementReview && c.DevnetTestUSDTSettlements
	}
	for _, r := range []Realm{Admin, Merchant} {
		kind, secret, aud := idcodec.Admin, c.AdminSecret, session.AdminAudience
		if r == Merchant {
			kind, secret, aud = idcodec.Merchant, c.MerchantSecret, session.MerchantAudience
		}
		codec, err := idcodec.New(idSecret, kind)
		if err != nil {
			return nil, err
		}
		s.codecs[r] = codec
		s.tokens[r], err = session.NewForAudience(session.Config{Secret: secret}, namespace, codec, aud)
		if err != nil {
			return nil, err
		}
		s.limits[r] = auth.NewRedisLimiter(client, namespace+":backoffice:"+string(r), cfg)
	}
	var err error
	s.codecs[LimitPlan], err = idcodec.New(idSecret, idcodec.TransferLimitPlan)
	if err != nil {
		return nil, err
	}
	s.codecs[Withdrawal], err = idcodec.New(idSecret, idcodec.Withdrawal)
	if err != nil {
		return nil, err
	}
	s.codecs[RewardTransfer], err = idcodec.New(idSecret, idcodec.RewardTransfer)
	if err != nil {
		return nil, err
	}
	for realm, kind := range map[Realm]idcodec.Kind{
		TreasuryMoveRealm:  idcodec.TreasuryMove,
		SolSettlementRealm: idcodec.MerchantSolSettlement, SolSettlementQuoteRealm: idcodec.MerchantSolSettlementQuote,
		TONRefundRealm: idcodec.MerchantTONRefund, TONRefundFeeRealm: idcodec.MerchantTONRefundFee,
		BaseRefundRealm: idcodec.MerchantBaseRefund, BaseRefundFeeRealm: idcodec.MerchantBaseRefundFee,
		SolRefundRealm: idcodec.MerchantSolRefund, SolRefundFeeRealm: idcodec.MerchantSolRefundFee,
		RefundRealm: idcodec.MerchantRefund, DeliveryRealm: idcodec.MerchantDelivery,
		Task: idcodec.Task, DrawVersion: idcodec.DrawVersion, Enterprise: idcodec.Enterprise,
		SolCreditRealm:      idcodec.Deposit,
		ReceiveRequestRealm: idcodec.ChainReceiveRequest, TransferEventRealm: idcodec.ChainTransferEvent, VoucherRealm: idcodec.LedgerVoucher,
		MerchantProfile: idcodec.MerchantProfile, OrderRealm: idcodec.MerchantOrder, PaymentRealm: idcodec.Payment,
	} {
		s.codecs[realm], err = idcodec.New(idSecret, kind)
		if err != nil {
			return nil, err
		}
	}
	if err = s.configureCheckoutTargets(c.CheckoutReturnTargets); err != nil {
		return nil, err
	}
	if c.WebhookSeed != "" {
		s.webhook, err = newWebhookSender(c, namespace, localPaymentsEnabled)
		if err != nil {
			return nil, err
		}
	}
	s.dummy, err = bcrypt.GenerateFromPassword([]byte("nonexistent-account-dummy-password"), bcrypt.DefaultCost)
	return s, err
}
func (s *Service) Idx(r Realm, id int64) (string, error) {
	if id == 0 {
		return "", nil
	}
	if r == Product {
		return s.UserIdx.Encode(id)
	}
	c := s.codecs[r]
	if c == nil {
		return "", apperror.New(apperror.InvalidArgument, nil)
	}
	return c.Encode(id)
}
func (s *Service) Decode(r Realm, idx string) (int64, error) {
	if r == Product {
		return s.UserIdx.Decode(idx)
	}
	c := s.codecs[r]
	if c == nil {
		return 0, apperror.New(apperror.InvalidArgument, nil)
	}
	return c.Decode(idx)
}
func (s *Service) Issue(r Realm, u *Account) (string, *session.Claims, error) {
	t := s.tokens[r]
	if t == nil {
		return "", nil, session.ErrInvalid
	}
	return t.Issue(u.Id, u.AuthVersion)
}
func (s *Service) Authenticate(ctx context.Context, r Realm, raw, trace string) (Authorization, error) {
	t := s.tokens[r]
	if t == nil {
		return Authorization{}, session.ErrInvalid
	}
	claims, id, err := t.Parse(raw)
	if err != nil {
		return Authorization{}, err
	}
	u, err := s.store.cached(ctx, r, id)
	if errors.Is(err, sqlx.ErrNotFound) {
		err = session.ErrInvalid
	}
	if err != nil {
		return Authorization{}, err
	}
	if u.Status != usermodel.StatusActive || u.AuthVersion != claims.AuthVersion {
		return Authorization{}, session.ErrInvalid
	}
	renew, err := t.Renewal(claims, id)
	return Authorization{Actor: Actor{Realm: r, ID: id, Version: claims.AuthVersion, TraceID: trace}, Account: u, Renewal: renew}, err
}
func (s *Service) check(ctx context.Context, m *store, a Actor, management, lock bool) (*Account, error) {
	if a.Realm == Super {
		if management {
			return nil, nil
		}
		return nil, session.ErrInvalid
	}
	if management && a.Realm != Admin {
		return nil, apperror.New(apperror.PermissionDenied, nil)
	}
	var u *Account
	var err error
	if !lock {
		u, err = m.cached(ctx, a.Realm, a.ID)
	} else {
		u, err = m.find(ctx, a.Realm, a.ID, true)
	}
	if errors.Is(err, sqlx.ErrNotFound) {
		return nil, session.ErrInvalid
	}
	if err != nil {
		return nil, err
	}
	if u.Status != usermodel.StatusActive || u.AuthVersion != a.Version {
		return nil, session.ErrInvalid
	}
	if management && u.MustChangePassword != 0 {
		return nil, apperror.New(apperror.PermissionDenied, nil)
	}
	return u, nil
}
func passwordHash(password string) (string, error) {
	if len(password) < PasswordMinBytes || len(password) > PasswordMaxBytes {
		return "", apperror.New(apperror.InvalidArgument, nil)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}
func reasonOK(reason string) bool {
	return strings.TrimSpace(reason) != "" && len([]rune(reason)) <= 512
}
func bump(u *Account) error {
	if u.AuthVersion == math.MaxInt64 {
		return apperror.New(apperror.Conflict, errors.New("authentication version exhausted"))
	}
	u.AuthVersion++
	return nil
}
func (s *Service) audit(ctx context.Context, m *store, a Actor, action string, r Realm, u *Account, before, after, reason, result string) error {
	row := &model.BackofficeAudit{ActorRealm: string(a.Realm), ActorId: a.ID, Action: action, TargetRealm: string(r), BeforeValue: before, AfterValue: after, Reason: reason, Result: result, TraceId: a.TraceID}
	if u != nil {
		row.TargetId = u.Id
		row.TargetEmail = u.Email
	}
	_, err := model.NewBackofficeAuditModel(m.conn).Insert(ctx, row)
	return err
}

// Login and failed operations are diagnostic; their audit must not replace the result.
func (s *Service) record(ctx context.Context, a Actor, action string, r Realm, u *Account, reason, result string) {
	call, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := s.audit(call, s.store, a, action, r, u, "", "", reason, result); err != nil {
		logx.WithContext(ctx).Errorw("backoffice audit failed", logx.Field("action", action), logx.Field("realm", r), logx.Field("cause", err))
	}
}
func (s *Service) failure(ctx context.Context, a Actor, action string, r Realm, u *Account, reason string, cause error) error {
	result := ResultFailure
	var txFailure *transaction.Failure
	if errors.As(cause, &txFailure) && txFailure.Unknown() {
		result = ResultUnknown
	}
	s.record(ctx, a, action, r, u, reason, result)
	return cause
}
func (s *Service) List(ctx context.Context, a Actor, r Realm, page int64) ([]ListedAccount, error) {
	if _, err := s.check(ctx, s.store, a, true, false); err != nil {
		return nil, err
	}
	return s.store.list(ctx, r, page)
}
func (s *Service) Audits(ctx context.Context, a Actor, page int64) ([]model.BackofficeAudit, error) {
	if page < 1 || page > 1000000 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	if _, err := s.check(ctx, s.store, a, true, false); err != nil {
		return nil, err
	}
	rows := []model.BackofficeAudit{}
	err := s.store.conn.QueryRowsCtx(ctx, &rows, "SELECT * FROM backoffice_audit ORDER BY id DESC LIMIT ? OFFSET ?", PageSize, (page-1)*PageSize)
	return rows, err
}
