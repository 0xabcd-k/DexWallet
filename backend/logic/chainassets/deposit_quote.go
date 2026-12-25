package chainassets

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/0xabcd-k/DexWallet/backend/logic/marketdata"
	"github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/shopspring/decimal"
)

// DefaultMerchantReviewDelay is also used for Base and TON offers predating
// the review interval snapshot. It never changes signing or execution windows.
const DefaultMerchantReviewDelay = 10 * time.Minute

// Gas estimates are in the network's native coin. Rate inputs come either
// from the static test sheet (Unix seconds) or from the shared market table.
type DepositQuoteConfig struct {
	TONCombinedUSDTExecution  bool                  `json:",optional"`
	TONMerchantUSDTExecution  bool                  `json:",optional"`
	TONTestUSDTBeneficiary    bool                  `json:",optional"`
	TONNativeBeneficiary      bool                  `json:",optional"`
	TRONTestUSDTBeneficiary   bool                  `json:",optional"`
	TRONTRXBeneficiary        bool                  `json:",optional"`
	BaseETHBeneficiary        bool                  `json:",optional"`
	BaseUSDCBeneficiary       bool                  `json:",optional"`
	SolanaTestUSDTBeneficiary bool                  `json:",optional"`
	SolanaUSDCBeneficiary     bool                  `json:",optional"`
	SolanaSOLBeneficiary      bool                  `json:",optional"`
	TONTestUSDTExecution      bool                  `json:",optional"`
	TONNativeExecution        bool                  `json:",optional"`
	TRONTestUSDTExecution     bool                  `json:",optional"`
	TRONTRXExecution          bool                  `json:",optional"`
	BaseETHExecutionWindow    time.Duration         `json:",optional"`
	BaseUSDCExecutionWindow   time.Duration         `json:",optional"`
	BaseETHReviewAfter        time.Duration         `json:",optional"`
	BaseUSDCReviewAfter       time.Duration         `json:",optional"`
	TONNativeReviewAfter      time.Duration         `json:",optional"`
	TONTestUSDTReviewAfter    time.Duration         `json:",optional"`
	SolanaTestUSDTReviewAfter time.Duration         `json:",optional"`
	SolanaUSDCReviewAfter     time.Duration         `json:",optional"`
	SolanaSOLReviewAfter      time.Duration         `json:",optional"`
	TONTestUSDT               *TONDepositFeeConfig  `json:",optional"`
	TONNative                 *TONDepositFeeConfig  `json:",optional"`
	TRONTestUSDT              *TRONDepositFeeConfig `json:",optional"`
	TRONTRX                   *TRONDepositFeeConfig `json:",optional"`
	BaseETH                   *BaseDepositFeeConfig `json:",optional"`
	BaseUSDC                  *BaseDepositFeeConfig `json:",optional"`
	Version                   string
	AsOf                      int64                   `json:",optional"`
	ValidUntil                int64                   `json:",optional"`
	Market                    *DepositMarketConfig    `json:",optional"`
	SolanaSOL                 *SolanaDepositFeeConfig `json:",optional"`
	SolanaUSDC                *SolanaDepositFeeConfig `json:",optional"`
	SolanaTestUSDT            *SolanaDepositFeeConfig `json:",optional"`
	Assets                    []DepositQuoteRate
}

type DepositQuoteRate struct {
	AssetID      string
	USDPerCoin   string `json:",optional"`
	EstimatedGas string
}

const depositPreviewTTL = 30 * time.Second
const testSheetSource = "test_sheet"

var rateSyntax = regexp.MustCompile(`^(0|[1-9][0-9]{0,17})(\.[0-9]{1,18})?$`)
var versionSyntax = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type depositAsset struct {
	network       Network
	asset, native Asset
	rate, gas     decimal.Decimal
}

type depositBook struct {
	tonCombinedUSDTExecution      bool
	tonMerchantUSDTExecution      bool
	beneficiaryAssets             map[string]bool
	tonExecution                  map[string]bool
	tronExecution                 map[string]bool
	baseETHWindow, baseUSDCWindow time.Duration
	merchantReviewDelayMS         map[string]int64
	solReviewAfter                map[string]time.Duration
	ton                           map[string]*tonDepositRoute
	tron                          map[string]*nileDepositRoute
	base                          map[string]*baseDepositRoute
	market                        *DepositMarketConfig
	solana                        map[string]*solanaDepositRoute
	version                       string
	asOf, until                   int64
	assets                        map[string]depositAsset
}

func newDepositBook(c *DepositQuoteConfig, networks []Network, testMint, tonMaster string) (depositBook, error) {
	var book depositBook
	if c == nil {
		return book, nil
	}
	if !versionSyntax.MatchString(c.Version) || len(c.Assets) == 0 {
		return book, fmt.Errorf("invalid deposit quote version or empty asset list")
	}
	if c.Market == nil {
		if c.AsOf <= 0 || c.ValidUntil <= c.AsOf {
			return book, fmt.Errorf("invalid static deposit quote time window")
		}
	} else if c.Market.Source != marketdata.Kraken || c.Market.MaxAge < time.Second || c.AsOf != 0 || c.ValidUntil != 0 {
		return book, fmt.Errorf("exchange rates require a supported source, MaxAge of at least one second and no static time window")
	}
	if c.SolanaSOLBeneficiary && c.SolanaSOLReviewAfter <= 0 {
		return book, fmt.Errorf("beneficiary deposits require a signable Devnet SOL route")
	}
	if c.SolanaUSDCBeneficiary && c.SolanaUSDCReviewAfter <= 0 {
		return book, fmt.Errorf("beneficiary deposits require a signable Devnet USDC route")
	}
	if c.SolanaSOLReviewAfter != 0 && (c.SolanaSOL == nil || c.SolanaSOLReviewAfter < time.Second) {
		return book, fmt.Errorf("SOL authorization requires a Devnet SOL wallet route and a positive review interval of at least one second")
	}
	if c.SolanaUSDCReviewAfter != 0 && (c.SolanaUSDC == nil || c.SolanaUSDCReviewAfter < time.Second) {
		return book, fmt.Errorf("USDC authorization requires a Devnet USDC route and review interval of at least one second")
	}
	if c.SolanaTestUSDTBeneficiary && c.SolanaTestUSDTReviewAfter <= 0 {
		return book, fmt.Errorf("beneficiary deposits require a signable Devnet test USDT route")
	}
	if c.SolanaTestUSDTReviewAfter != 0 && (c.SolanaTestUSDT == nil || c.SolanaTestUSDTReviewAfter < time.Second) {
		return book, fmt.Errorf("test USDT authorization requires a Devnet test USDT route and review interval of at least one second")
	}
	if c.BaseUSDCBeneficiary && c.BaseUSDCExecutionWindow <= 0 {
		return book, fmt.Errorf("beneficiary deposits require a signable Base Sepolia USDC route")
	}
	if c.BaseUSDCExecutionWindow != 0 && (c.BaseUSDC == nil || c.BaseUSDCExecutionWindow < time.Second) {
		return book, fmt.Errorf("Base USDC execution requires a wallet route and a positive signing window")
	}
	if c.BaseETHBeneficiary && c.BaseETHExecutionWindow <= 0 {
		return book, fmt.Errorf("beneficiary deposits require a signable Base Sepolia ETH route")
	}
	if c.BaseETHExecutionWindow != 0 && (c.BaseETH == nil || c.BaseETHExecutionWindow < time.Second) {
		return book, fmt.Errorf("Base ETH execution requires a wallet route and a positive signing window")
	}
	if c.TRONTRXBeneficiary && !c.TRONTRXExecution {
		return book, fmt.Errorf("beneficiary deposits require a signable Nile TRX route")
	}
	if c.TRONTRXExecution && c.TRONTRX == nil {
		return book, fmt.Errorf("Nile TRX execution requires a delegated bandwidth route")
	}
	if c.TRONTestUSDTBeneficiary && !c.TRONTestUSDTExecution {
		return book, fmt.Errorf("beneficiary deposits require a signable Nile test USDT route")
	}
	if c.TRONTestUSDTExecution && c.TRONTestUSDT == nil {
		return book, fmt.Errorf("Nile USDT execution requires a delegated resource route")
	}
	if c.TONNativeBeneficiary && !c.TONNativeExecution {
		return book, fmt.Errorf("TON native beneficiary deposits require native execution")
	}
	if c.TONNativeExecution && c.TONNative == nil {
		return book, fmt.Errorf("TON execution requires a native testnet relay route")
	}
	if c.TONTestUSDTBeneficiary && !c.TONTestUSDTExecution {
		return book, fmt.Errorf("TON test USDT beneficiary deposits require Jetton execution")
	}
	if c.TONTestUSDTExecution && (c.TONTestUSDT == nil || tonMaster != TONDepositTestMaster) {
		return book, fmt.Errorf("Jetton execution requires the canonical test USDT relay route")
	}
	if c.TONMerchantUSDTExecution && !c.TONTestUSDTExecution {
		return book, fmt.Errorf("merchant test USDT execution requires the test USDT relay")
	}
	if c.TONCombinedUSDTExecution && !c.TONMerchantUSDTExecution {
		return book, fmt.Errorf("combined test USDT execution requires merchant Jetton execution")
	}
	book = depositBook{tonCombinedUSDTExecution: c.TONCombinedUSDTExecution, tonMerchantUSDTExecution: c.TONMerchantUSDTExecution, beneficiaryAssets: map[string]bool{tonDepositAsset: c.TONNativeBeneficiary, TONDepositTestUSDT: c.TONTestUSDTBeneficiary, nileDepositUSDTID: c.TRONTestUSDTBeneficiary, TRONNileTRX: c.TRONTRXBeneficiary, BaseSepoliaETH: c.BaseETHBeneficiary, baseusdc.AssetID: c.BaseUSDCBeneficiary, SolanaDevnetSOL: c.SolanaSOLBeneficiary, SolanaDevnetUSDC: c.SolanaUSDCBeneficiary}, tonExecution: map[string]bool{tonDepositAsset: c.TONNativeExecution, TONDepositTestUSDT: c.TONTestUSDTExecution}, tronExecution: map[string]bool{TRONNileTRX: c.TRONTRXExecution, nileDepositUSDTID: c.TRONTestUSDTExecution}, baseETHWindow: c.BaseETHExecutionWindow, baseUSDCWindow: c.BaseUSDCExecutionWindow, solReviewAfter: map[string]time.Duration{SolanaDevnetSOL: c.SolanaSOLReviewAfter, SolanaDevnetUSDC: c.SolanaUSDCReviewAfter}, market: c.Market, version: c.Version, asOf: c.AsOf, until: c.ValidUntil, assets: make(map[string]depositAsset)}
	book.merchantReviewDelayMS = make(map[string]int64)
	for asset, delay := range map[string]time.Duration{
		BaseSepoliaETH: c.BaseETHReviewAfter, baseusdc.AssetID: c.BaseUSDCReviewAfter,
		TONTestnetNative: c.TONNativeReviewAfter, TONDepositTestUSDT: c.TONTestUSDTReviewAfter,
	} {
		if delay == 0 {
			delay = DefaultMerchantReviewDelay
		}
		if delay < time.Second {
			return book, fmt.Errorf("merchant review interval for %s must be at least one second", asset)
		}
		book.merchantReviewDelayMS[asset] = delay.Milliseconds()
	}
	catalog := make(map[string]depositAsset)
	for _, n := range networks {
		if n.Testnet {
			for _, a := range n.Assets {
				catalog[a.ID] = depositAsset{network: n, asset: a, native: n.Assets[0]}
			}
		}
	}
	for _, row := range c.Assets {
		entry, ok := catalog[row.AssetID]
		if _, repeat := book.assets[row.AssetID]; !ok || repeat {
			return book, fmt.Errorf("unknown, non-testnet or repeated quote asset %q", row.AssetID)
		}
		if c.Market == nil {
			if !rateSyntax.MatchString(row.USDPerCoin) {
				return book, fmt.Errorf("invalid USD rate for %s", row.AssetID)
			}
			entry.rate, _ = decimal.NewFromString(row.USDPerCoin)
			if !entry.rate.IsPositive() {
				return book, fmt.Errorf("zero USD rate for %s", row.AssetID)
			}
		} else if row.USDPerCoin != "" {
			return book, fmt.Errorf("static USD rate for %s conflicts with market source", row.AssetID)
		}
		// Only an explicitly configured zero represents zero estimated cost.
		if row.EstimatedGas != "0" {
			if _, err := chainQuantity(entry.network, entry.native, row.EstimatedGas); err != nil {
				return book, fmt.Errorf("invalid native gas estimate for %s: %w", row.AssetID, err)
			}
		}
		entry.gas, _ = decimal.NewFromString(row.EstimatedGas)
		book.assets[row.AssetID] = entry
	}
	for _, entry := range book.assets {
		if _, ok := book.assets[entry.native.ID]; !ok {
			return book, fmt.Errorf("missing native USD rate %s for %s", entry.native.ID, entry.asset.ID)
		}
	}
	tonTokenID := asset(TONTestnet, "USDT", tonMaster, tonJettonDecimals, TestFixture).ID
	book.ton = make(map[string]*tonDepositRoute)
	for id, config := range map[string]*TONDepositFeeConfig{tonDepositAsset: c.TONNative, tonTokenID: c.TONTestUSDT} {
		if config == nil {
			continue
		}
		entry, ok := book.assets[id]
		if !ok || !entry.network.Enabled {
			return book, fmt.Errorf("TON preview requires the matching testnet asset, endpoint and rates for %s", id)
		}
		if id == tonTokenID && !sameAddress(entry.network, tonMaster, tonDepositMaster) {
			return book, fmt.Errorf("TON USDT preview requires the verified testnet master")
		}
		route, err := newTONDepositRoute(*config, entry.network)
		if err != nil {
			return book, err
		}
		book.ton[id] = route
	}
	book.tron = make(map[string]*nileDepositRoute)
	for id, config := range map[string]*TRONDepositFeeConfig{TRONNileTRX: c.TRONTRX, nileDepositUSDTID: c.TRONTestUSDT} {
		if config == nil {
			continue
		}
		entry, ok := book.assets[id]
		if !ok || !entry.network.Enabled {
			return book, fmt.Errorf("wallet fee preview for %s requires the matching Nile asset, endpoint and prices", id)
		}
		route, err := newNileDepositRoute(*config)
		if err != nil {
			return book, err
		}
		book.tron[id] = route
	}
	book.base = make(map[string]*baseDepositRoute)
	for id, config := range map[string]*BaseDepositFeeConfig{BaseSepoliaETH: c.BaseETH, baseusdc.AssetID: c.BaseUSDC} {
		if config == nil {
			continue
		}
		entry, ok := book.assets[id]
		if !ok || !entry.network.Enabled {
			return book, fmt.Errorf("wallet fee preview for %s requires a Base Sepolia endpoint and configured prices", id)
		}
		route, err := newBaseDepositRoute(id, *config)
		if err != nil {
			return book, err
		}
		book.base[id] = route
	}
	book.solana = make(map[string]*solanaDepositRoute)
	routes := map[string]*SolanaDepositFeeConfig{SolanaDevnetSOL: c.SolanaSOL, SolanaDevnetUSDC: c.SolanaUSDC}
	if c.SolanaTestUSDT != nil {
		id := SolanaDevnetTestUSDTPrefix + testMint
		if _, valid := SolanaTokenMint(id); !valid {
			return book, fmt.Errorf("Solana test USDT wallet fee preview requires a dedicated Devnet TestUSDTContract")
		}
		routes[id] = c.SolanaTestUSDT
		book.solReviewAfter[id] = c.SolanaTestUSDTReviewAfter
		book.beneficiaryAssets[id] = c.SolanaTestUSDTBeneficiary
	}
	for id, config := range routes {
		if config == nil {
			continue
		}
		entry, ok := book.assets[id]
		if !ok || !entry.network.Enabled {
			return book, fmt.Errorf("wallet fee preview for %s requires a Devnet endpoint and a configured asset", id)
		}
		route, err := newSolanaDepositRoute(*config)
		if err != nil {
			return book, err
		}
		book.solana[id] = route
	}
	return book, nil
}

// DepositBeneficiary is resolved from the public user idx before the payer sees the quote.
type DepositBeneficiary struct {
	UserID int64
	Idx    string
}

func (b *DepositBeneficiary) PublicIdx() string {
	if b == nil {
		return ""
	}
	return b.Idx
}

type DepositPreview struct {
	tonGap                    *tonGap
	baseShortfallNonce        [32]byte // reconstructed from the signed terms, never read from a deposit quote
	IndependentJettonReceipt  string   `json:"-"`
	IndependentJettonAtoms    int64    `json:"-"`
	IndependentReserveCapNano int64    `json:"-"`
	IndependentTONReturnNano  int64    `json:"-"` // set only from a verified refund event

	TONChangeReserve                string              `json:",omitempty"`
	TONChangeBudget                 string              `json:",omitempty"`
	TONChangeCapUSD                 string              `json:",omitempty"`
	TONFailureFeeCapUSD             string              `json:",omitempty"`
	GrossUSD                        string              `json:",omitempty"`
	BaseFailureFeeCapUSD            string              `json:",omitempty"`
	BasePaymentCapUSD               string              `json:",omitempty"`
	BaseChangeCapUSD                string              `json:",omitempty"`
	BaseChangeGas                   *BaseChangeGasQuote `json:",omitempty"`
	CombinedBalanceUSD              string              `json:",omitempty"`
	SolFailureFeeCapUSD             string              `json:",omitempty"`
	FeeFundingPending               bool                `json:",omitempty"`
	MerchantReviewDelayMS           int64               `json:",omitempty"`
	MerchantOrderIdx                string              `json:",omitempty"`
	Beneficiary                     *DepositBeneficiary `json:",omitempty"`
	TON                             *TONDepositTerms    `json:",omitempty"`
	TRONReference                   *tronnative.Head    `json:",omitempty"`
	BaseValidBefore                 int64
	SolOrderIdx, SolMessage         string
	SolLastValidHeight, SolReviewAt int64
	SolBlockhashSlot                int64 `json:",omitempty"`
	QuoteIdx, MaxGas                string
	// Server-side terms retained with a wallet quote for subsequent order checks.
	Recipient, FeePayer, GasUSDPerCoin, RuleVersion  string
	PayDecimals, GasDecimals                         int
	EmulatedMessageHash, RelayAttached, RelaySurplus string
	EstimatedSenderPaidGas                           string `json:",omitempty"`
	JettonExcess                                     string
	DelegatedEnergy                                  int64
	DelegatedBandwidth                               int
	AssetID, TargetUSD, USDPerCoin, PayQuantity      string
	GasAssetID, EstimatedGas, GasUSD, NetUSD         string
	AccountFunding, AccountFundingUSD                string
	WalletFeePreview                                 bool
	WalletAddress, MessageSHA256, FeeBlockHash       string
	Version, RateSource                              string
	AsOf, QuotedAt, ExpiresAt                        int64
}

// Successful collection can finance the principal transaction fee. A failed
// transfer needs an independent source authorized for that order.
func (q DepositPreview) HasUnfundedSponsoredFees() bool {
	if q.TON != nil && q.TONFailureFeeCapUSD != "" {
		_, err := q.TONFailureBudget()
		return err != nil
	}
	if q.BaseFailureFeeCapUSD != "" {
		cap, err := q.BaseDepositFailureBudget()
		return err != nil || cap.StringFixed(2) != q.BaseFailureFeeCapUSD
	}
	if q.BasePaymentCapUSD != "" && q.BaseValidBefore > 0 && q.MerchantOrderIdx != "" {
		a, err := q.BaseGasBudgets()
		return err != nil || a.PaymentUSD.StringFixed(2) != q.BasePaymentCapUSD || a.ChangeUSD.StringFixed(2) != q.BaseChangeCapUSD
	}
	if q.SolOrderIdx != "" && q.SolFailureFeeCapUSD != "" {
		cap, err := q.SolFailureBudget()
		return err != nil || q.SolFailureFeeCapUSD != cap.StringFixed(2)
	}
	return q.MerchantOrderIdx != "" || q.SolOrderIdx != "" || q.BaseValidBefore > 0 || q.TRONReference != nil || q.TON != nil
}

// Solana verifies the fixed fee of the complete signed message, including both
// signatures. A failed transaction transfers neither principal nor ATA funding.
func (q DepositPreview) SolFailureBudget() (decimal.Decimal, error) {
	fee, e1 := decimal.NewFromString(q.EstimatedGas)
	rate, e2 := decimal.NewFromString(q.GasUSDPerCoin)
	lamports := fee.Shift(9)
	if q.SolOrderIdx == "" || !merchantSolAsset(q.AssetID) || q.GasAssetID != SolanaDevnetSOL || e1 != nil || e2 != nil || !rate.IsPositive() || !lamports.IsPositive() || !lamports.IsInteger() || !lamports.BigInt().IsInt64() || fee.Mul(rate).String() != q.GasUSD {
		return decimal.Zero, errors.New("invalid fixed Solana fee or locked USD rate")
	}
	usd, _ := account.Lookup(account.KindUSD)
	cap := fee.Mul(rate).Truncate(usd.Scale)
	return cap, usd.ValidateBalances(cap, decimal.Zero)
}

func (q DepositPreview) TONFailureBudget() (decimal.Decimal, error) {
	fee, feeErr := decimal.NewFromString(q.EstimatedGas)
	rate, rateErr := decimal.NewFromString(q.GasUSDPerCoin)
	if q.TON == nil || !q.TON.SeparatePlatformStorage || !q.WalletFeePreview ||
		(q.AssetID != TONTestnetNative && q.AssetID != TONDepositTestUSDT) || q.GasAssetID != TONTestnetNative ||
		feeErr != nil || !fee.IsPositive() || !fee.Shift(9).IsInteger() || !fee.Shift(9).BigInt().IsInt64() ||
		rateErr != nil || !rate.IsPositive() || fee.Mul(rate).String() != q.GasUSD ||
		(q.AssetID == TONTestnetNative && q.USDPerCoin != q.GasUSDPerCoin) {
		return decimal.Zero, errors.New("invalid TON deposit gas terms")
	}
	usd, _ := account.Lookup(account.KindUSD)
	if q.MerchantOrderIdx != "" && q.AssetID == TONDepositTestUSDT {
		paid, err := decimal.NewFromString(q.EstimatedSenderPaidGas)
		if err != nil || paid.IsNegative() || paid.GreaterThan(fee) || !paid.Shift(9).IsInteger() {
			return decimal.Zero, errors.New("invalid merchant Jetton wallet-paid gas")
		}
		fee = fee.Sub(paid)
	}
	cap := fee.Mul(rate).Truncate(usd.Scale)
	if cap.StringFixed(2) != q.TONFailureFeeCapUSD {
		return decimal.Zero, errors.New("TON failure fee cap differs from locked rate")
	}
	return cap, usd.ValidateBalances(cap, decimal.Zero)
}

func (s *Service) SupportsBeneficiaryDeposit(assetID string) bool {
	return s.quotes.beneficiaryAssets[assetID]
}

// A beneficiary order fixes the payer's gross budget. Self deposits and merchants
// use a target credit. The beneficiary is resolved before quoting either step.
type depositAmount struct {
	tonGap        *tonGap
	usd           string
	beneficiary   *DepositBeneficiary
	merchantOrder string
}

func (s *Service) PreviewBeneficiaryDeposit(ctx context.Context, user int64, b DepositBeneficiary, assetID, grossUSD, address string) (DepositPreview, error) {
	if !s.SupportsBeneficiaryDeposit(assetID) || b.UserID <= 0 || b.UserID == user || b.Idx == "" {
		return DepositPreview{}, badTarget("unsupported beneficiary deposit")
	}
	amount := depositAmount{usd: grossUSD, beneficiary: &b}
	if address == "" {
		return s.previewDepositAmount(ctx, assetID, amount, time.Now())
	}
	return s.previewWalletAmount(ctx, user, assetID, amount, address)
}

func (s *Service) PreviewWalletDeposit(ctx context.Context, user int64, assetID, targetUSD, address string) (DepositPreview, error) {
	return s.previewWalletAmount(ctx, user, assetID, depositAmount{usd: targetUSD}, address)
}

func (s *Service) previewWalletAmount(ctx context.Context, user int64, assetID string, amount depositAmount, address string) (DepositPreview, error) {
	if assetID == tonDepositAsset || s.quotes.ton[assetID] != nil {
		return s.previewTONDeposit(ctx, user, assetID, amount, address, time.Now)
	}
	if assetID == TRONNileTRX || assetID == nileDepositUSDTID {
		return s.previewNileDeposit(ctx, user, assetID, amount, address)
	}
	if assetID == BaseSepoliaETH || assetID == baseusdc.AssetID {
		return s.previewBasePayment(ctx, user, assetID, amount, address, false)
	}
	return s.previewSolanaDeposit(ctx, user, assetID, amount, address)
}

func (s *Service) PreviewDeposit(assetID, targetUSD string, now time.Time) (DepositPreview, error) {
	return s.PreviewDepositContext(context.Background(), assetID, targetUSD, now)
}

func (s *Service) PreviewDepositContext(ctx context.Context, assetID, targetUSD string, now time.Time) (DepositPreview, error) {
	return s.previewDepositAmount(ctx, assetID, depositAmount{usd: targetUSD}, now)
}

func (s *Service) previewDepositAmount(ctx context.Context, assetID string, amount depositAmount, now time.Time) (DepositPreview, error) {
	prices, err := s.depositPrices(ctx, assetID, now)
	if err != nil {
		return DepositPreview{}, err
	}
	return s.depositQuote(assetID, amount, s.quotes.assets[assetID].gas, decimal.Zero, now, prices)
}

func (s *Service) depositQuote(assetID string, amount depositAmount, gas, senderPaid decimal.Decimal, now time.Time, prices depositPrices) (DepositPreview, error) {
	var empty DepositPreview
	usd, _ := account.Lookup(account.KindUSD)
	if !rateSyntax.MatchString(amount.usd) {
		return empty, badTarget("invalid target USD amount")
	}
	target, _ := decimal.NewFromString(amount.usd)
	if !target.IsPositive() || target.Exponent() < -usd.Scale {
		return empty, badTarget("target USD must be a positive amount in cents")
	}
	entry := s.quotes.assets[assetID]
	if senderPaid.IsNegative() || senderPaid.GreaterThan(gas) {
		return empty, invalid("inconsistent wallet-paid gas")
	}
	gasUSD := gas.Mul(prices.native)
	walletFeeUSD := senderPaid.Mul(prices.native)
	scale := int32(entry.asset.Decimals)
	var quantity, net decimal.Decimal
	var grossUSD string
	if amount.beneficiary != nil {
		if err := usd.ValidateBalances(target, decimal.Zero); err != nil {
			return empty, badTarget("gross USD exceeds account capacity")
		}
		// The wallet may pay part of the fee in native coin in addition to the
		// transfer. Keep both inside the budget and recover only the unpaid fee.
		var remainder decimal.Decimal
		quantity, remainder = target.Sub(walletFeeUSD).QuoRem(prices.pay, scale)
		if remainder.GreaterThanOrEqual(decimal.New(1, -usd.Scale)) {
			return empty, badTarget("asset precision cannot represent the USD budget within one cent")
		}
		net = target.Sub(gasUSD).Truncate(usd.Scale)
		if !net.IsPositive() {
			return empty, badTarget("gross deposit cannot cover gas and one cent of credit")
		}
		grossUSD = target.StringFixed(usd.Scale)
		// Older history readers display TargetUSD as the quoted recipient credit.
		target = net
	} else if amount.merchantOrder != "" {
		principal, fee := merchantCoinAmounts(target, gasUSD.Sub(walletFeeUSD), prices.pay, scale)
		quantity, net = principal.Add(fee), target
	} else {
		// The sending wallet funds its own share directly in the native coin.
		recoverableUSD := gasUSD.Sub(walletFeeUSD)
		rounded, remainder := target.Add(recoverableUSD).QuoRem(prices.pay, scale)
		if !remainder.IsZero() {
			rounded = rounded.Add(decimal.New(1, -scale))
		}
		quantity = rounded
		net = quantity.Mul(prices.pay).Sub(recoverableUSD).Truncate(usd.Scale)
	}
	pay, err := chainQuantity(entry.network, entry.asset, quantity.String())
	if err != nil {
		return empty, err
	}
	if err := usd.ValidateBalances(net, decimal.Zero); err != nil {
		return empty, badTarget("net USD exceeds account capacity")
	}
	expires := now.Add(depositPreviewTTL)
	if expires.After(prices.until) {
		expires = prices.until
	}
	return DepositPreview{
		RuleVersion: s.quotes.version, GasUSDPerCoin: prices.native.String(), PayDecimals: entry.asset.Decimals, GasDecimals: entry.native.Decimals,
		GrossUSD: grossUSD, Beneficiary: amount.beneficiary, AssetID: assetID, TargetUSD: target.StringFixed(usd.Scale), USDPerCoin: prices.pay.String(), PayQuantity: pay,
		GasAssetID: entry.native.ID, EstimatedGas: gas.String(), GasUSD: gasUSD.String(), NetUSD: net.StringFixed(usd.Scale),
		WalletFeePreview: s.quotes.ton[assetID] != nil || s.quotes.solana[assetID] != nil || s.quotes.base[assetID] != nil || s.quotes.tron[assetID] != nil,
		Version:          prices.version, RateSource: prices.source, AsOf: prices.asOf.UnixMilli(), QuotedAt: now.UnixMilli(), ExpiresAt: expires.UnixMilli(),
	}, nil
}

// ReceivedDepositUSD values the verified transfer before deducting any platform
// fee. For gross orders the locked USD principal includes the sub-atom FX
// remainder. A missing atom or a discrepancy of one cent cannot be credited.
func (q DepositPreview) ReceivedDepositUSD(received, rate decimal.Decimal) (decimal.Decimal, error) {
	if q.GrossUSD == "" {
		return received.Mul(rate), nil
	}
	gross, err := decimal.NewFromString(q.GrossUSD)
	if err != nil || !gross.IsPositive() || gross.Exponent() < -2 || q.Beneficiary == nil ||
		!received.IsPositive() || !rate.IsPositive() || q.PayDecimals < 0 || q.PayDecimals > 18 {
		return decimal.Zero, errors.New("invalid beneficiary gross terms")
	}
	principal := gross
	if q.EstimatedSenderPaidGas != "" {
		paid, e1 := decimal.NewFromString(q.EstimatedSenderPaidGas)
		gasRate, e2 := decimal.NewFromString(q.GasUSDPerCoin)
		if q.AssetID != TONDepositTestUSDT || e1 != nil || paid.IsNegative() || e2 != nil || !gasRate.IsPositive() {
			return decimal.Zero, errors.New("invalid gross deposit wallet-paid gas")
		}
		principal = principal.Sub(paid.Mul(gasRate))
	}
	quantity, remainder := principal.QuoRem(rate, int32(q.PayDecimals))
	if !quantity.Equal(received) || remainder.GreaterThanOrEqual(decimal.New(1, -2)) {
		return decimal.Zero, errors.New("received quantity differs from authorized USD budget")
	}
	return principal, nil
}
