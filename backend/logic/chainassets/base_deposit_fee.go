package chainassets

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseeth"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
)

const (
	// Largest submitted gas limit across the finalized EIP-3009 test transfers.
	baseUSDCReferenceGas = 125823
	// Type-2 unsigned envelope, empty access list, zero value and 292-byte
	// transferWithAuthorization calldata. See the RLP boundary test.
	baseUSDCUnsignedSize = 410
	// Single native-token allowance with six caveats, no dependencies and one
	// ETH payment to the platform EOA. Calibrated on the finalized redemption.
	baseETHReferenceGas = 391673
	baseETHUnsignedSize = 2362 // 2,244 bytes calldata plus the maximum unsigned envelope.
	// Delegation designation observed in the finalized Rabby and OKX tests.
	baseTestedDelegation = baseeth.AccountCode
)

type BaseDepositFeeConfig struct{ FeePayer, Recipient string }

type baseDepositRoute struct {
	BaseDepositFeeConfig
	referenceGas, unsignedSize int64
}

func newBaseDepositRoute(assetID string, config BaseDepositFeeConfig) (*baseDepositRoute, error) {
	payer, err := NormalizeBaseAddress(config.FeePayer)
	if err != nil || common.HexToAddress(payer) == (common.Address{}) {
		return nil, fmt.Errorf("invalid Base fee payer for %s", assetID)
	}
	recipient, err := NormalizeBaseAddress(config.Recipient)
	if err != nil || common.HexToAddress(recipient) == (common.Address{}) {
		return nil, fmt.Errorf("invalid Base recipient for %s", assetID)
	}
	terms, err := baseExecutionTerms(assetID)
	if err != nil {
		return nil, err
	}
	route := &baseDepositRoute{BaseDepositFeeConfig: BaseDepositFeeConfig{FeePayer: payer, Recipient: recipient}, referenceGas: int64(terms.gasLimit), unsignedSize: terms.unsignedSize}
	if assetID == BaseSepoliaETH && payer != recipient {
		return nil, fmt.Errorf("Base ETH allowance estimate requires the platform EOA as both redeemer and payee")
	}
	return route, nil
}

type baseFeeBlock struct {
	Hash          common.Hash
	Number        hexutil.Uint64
	Timestamp     hexutil.Uint64
	BaseFeePerGas *hexutil.Big
}

func (b baseFeeBlock) expiresAt() time.Time {
	return time.Unix(int64(b.Timestamp), 0).Add(depositPreviewTTL)
}

type baseFeeHistory struct {
	OldestBlock   hexutil.Uint64
	BaseFeePerGas []*hexutil.Big
	Reward        [][]*hexutil.Big
}

func (h baseFeeHistory) prices(block baseFeeBlock) (*big.Int, *big.Int, error) {
	if h.OldestBlock != block.Number || len(h.BaseFeePerGas) != 2 || h.BaseFeePerGas[0] == nil || h.BaseFeePerGas[1] == nil || len(h.Reward) != 1 || len(h.Reward[0]) != 1 || h.Reward[0][0] == nil {
		return nil, nil, invalid("incomplete Base fee history")
	}
	if h.BaseFeePerGas[0].ToInt().Cmp(block.BaseFeePerGas.ToInt()) != 0 || h.BaseFeePerGas[1].ToInt().Sign() == 0 {
		return nil, nil, invalid("Base fee history differs from fee block or lacks next base fee")
	}
	return h.BaseFeePerGas[1].ToInt(), h.Reward[0][0].ToInt(), nil
}

func (h baseFeeHistory) executionEstimate(block baseFeeBlock, referenceGas int64) (*big.Int, error) {
	next, priority, err := h.prices(block)
	if err != nil {
		return nil, err
	}
	price := new(big.Int).Add(next, priority)
	return price.Mul(price, big.NewInt(referenceGas)), nil
}

type baseDepositBudget struct {
	balance, execution, dataFee, operator *big.Int
	sponsorBalance                        hexutil.Big
}

func (s *Service) previewBasePayment(ctx context.Context, user int64, assetID string, amount depositAmount, address string, includeChangeGas bool) (DepositPreview, error) {
	estimate, err := s.estimateBasePayment(ctx, user, assetID, amount, address, includeChangeGas)
	if err != nil {
		return DepositPreview{}, err
	}
	if estimate.insufficient {
		return DepositPreview{}, apperror.New(apperror.InsufficientBalance, nil)
	}
	return s.basePaymentTerms(estimate.quote)
}

func (s *Service) basePaymentTerms(q DepositPreview) (DepositPreview, error) {
	if q.MerchantOrderIdx != "" {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return DepositPreview{}, err
		}
		q.QuoteIdx = hex.EncodeToString(id[:])
	}
	if window := s.quotes.baseExecutionWindow(q.AssetID); window > 0 {
		q.BaseValidBefore = time.UnixMilli(q.ExpiresAt).Add(window).Unix()
	}
	return q, nil
}

type basePaymentEstimate struct {
	quote        DepositPreview
	insufficient bool
}

// Use the payer balance from the same block as both fee calculations. Only
// funded, executable quotes receive an authorization ID and validity window.
func (s *Service) estimateBasePayment(ctx context.Context, user int64, assetID string, amount depositAmount, address string, includeChangeGas bool) (basePaymentEstimate, error) {
	var empty basePaymentEstimate
	order := amount.merchantOrder
	route := s.quotes.base[assetID]
	if route == nil {
		return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("Base wallet fee preview disabled for %s", assetID))
	}
	wallet, err := NormalizeBaseAddress(address)
	if err != nil || common.HexToAddress(wallet) == (common.Address{}) || wallet == route.Recipient || wallet == route.FeePayer {
		return empty, badTarget("invalid Base deposit source wallet")
	}
	start := time.Now()
	prices, err := s.depositPrices(ctx, assetID, start)
	if err != nil {
		return empty, err
	}
	if _, err = s.depositQuote(assetID, amount, decimal.Zero, decimal.Zero, start, prices); err != nil {
		return empty, err
	}
	if s.limiter == nil {
		return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("chain query limiter not configured"))
	}
	if err = s.limiter.Allow(ctx, user); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	entry := s.quotes.assets[assetID]
	estimateRoute := *route
	if order != "" && assetID == BaseSepoliaETH {
		estimateRoute.unsignedSize = merchantETHUnsignedSize
	}
	node, err := s.currentBaseFeeBlock(ctx, entry.network)
	if err != nil {
		return empty, err
	}
	budget, err := node.baseDepositEstimate(entry, &estimateRoute, wallet)
	if err != nil {
		return empty, err
	}
	total := new(big.Int).Add(budget.execution, budget.dataFee)
	total.Add(total, budget.operator)
	if total.BitLen() > 256 {
		return empty, apperror.New(apperror.ServiceUnavailable, invalid("Base network fee overflow"))
	}
	if budget.sponsorBalance.ToInt().Cmp(total) < 0 {
		return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("Base fee payer cannot cover estimated network cost"))
	}
	q, err := s.depositQuote(assetID, amount, decimal.NewFromBigInt(total, -int32(entry.native.Decimals)), decimal.Zero, start, prices)
	if err != nil {
		return empty, err
	}
	q.ExpiresAt = min(q.ExpiresAt, node.block.expiresAt().UnixMilli())
	if time.Now().UnixMilli() >= q.ExpiresAt {
		return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("Base fee block or rate expired during estimate"))
	}
	q.Recipient, q.FeePayer, q.WalletAddress = route.Recipient, route.FeePayer, address
	if order != "" {
		q.MerchantReviewDelayMS = s.quotes.merchantReviewDelayMS[assetID]
		q.MerchantOrderIdx, q.MaxGas, q.NetUSD = order, q.EstimatedGas, q.TargetUSD
		terms, err := merchantBaseTerms(q)
		if err != nil {
			return empty, err
		}
		q.PayQuantity = terms.Principal.Add(terms.FeeCap).String()
		if includeChangeGas {
			q.BaseChangeGas, err = node.merchantChangeQuote(q, terms, budget.balance)
			if err != nil {
				return empty, fmt.Errorf("quote Base merchant change: %w", err)
			}
		}
	}
	gross, _ := decimal.NewFromString(q.PayQuantity)
	insufficient := gross.Shift(int32(entry.asset.Decimals)).BigInt().Cmp(budget.balance) > 0
	q.FeeBlockHash = node.block.Hash.Hex()
	if time.Now().UnixMilli() >= q.ExpiresAt {
		return empty, apperror.New(apperror.ServiceUnavailable, invalid("Base quote expired"))
	}
	return basePaymentEstimate{quote: q, insufficient: insufficient}, nil
}

type baseFeeSnapshot struct {
	block baseFeeBlock
	tag   map[string]any
	rpc   func(string, any, any) error
}

func (s *Service) currentBaseFeeBlock(ctx context.Context, network Network) (baseFeeSnapshot, error) {
	var node baseFeeSnapshot
	endpoint := s.endpoints[BaseSepolia]
	if err := s.checkNetwork(ctx, network, endpoint); err != nil {
		return node, apperror.New(apperror.ServiceUnavailable, err)
	}
	rpc := func(method string, params any, out any) error {
		if err := s.rpc(ctx, network, endpoint, method, params, out); err != nil {
			return apperror.New(apperror.ServiceUnavailable, err)
		}
		return nil
	}
	if err := rpc("eth_getBlockByNumber", []any{"latest", false}, &node.block); err != nil {
		return node, err
	}
	// A fresh Sepolia head can be stamped just ahead of the local clock.
	// Wait for that instant within the caller's deadline; never quote a future block.
	if delay := time.Until(time.Unix(int64(node.block.Timestamp), 0)); delay > 0 && delay <= 2*time.Second {
		select {
		case <-ctx.Done():
			return node, ctx.Err()
		case <-time.After(delay):
		}
	}
	now := time.Now()
	if node.block.Hash == (common.Hash{}) || node.block.Number == 0 || node.block.BaseFeePerGas == nil || uint64(node.block.Timestamp) > uint64(now.Unix()) || !node.block.expiresAt().After(now) {
		return node, apperror.New(apperror.ServiceUnavailable, invalid("invalid or stale Base fee block"))
	}
	node.tag = map[string]any{"blockHash": node.block.Hash.Hex(), "requireCanonical": true}
	node.rpc = rpc
	return node, nil
}

func (node baseFeeSnapshot) readWord(to, data string) (*big.Int, error) {
	var word common.Hash // Each ABI uint256 must occupy exactly 32 bytes.
	if err := node.rpc("eth_call", []any{map[string]string{"to": to, "data": data}, node.tag}, &word); err != nil {
		return nil, err
	}
	return word.Big(), nil
}

func (node baseFeeSnapshot) checkBaseSource(wallet string, native bool) error {
	var code hexutil.Bytes
	if err := node.rpc("eth_getCode", []any{wallet, node.tag}, &code); err != nil {
		return err
	}
	if code.String() != baseTestedDelegation && (native || len(code) != 0) {
		return badTarget("unsupported Base deposit source account type")
	}
	return nil
}

// The user has not yet authorized the transfer. Read prices and balances
// only; exact execution simulation requires the user's later signed calldata.
func (node baseFeeSnapshot) baseDepositEstimate(entry depositAsset, route *baseDepositRoute, wallet string) (baseDepositBudget, error) {
	var b baseDepositBudget
	var err error
	rpc, tag := node.rpc, node.tag
	native := entry.asset.ID == BaseSepoliaETH
	if err := node.checkBaseSource(wallet, native); err != nil {
		return b, err
	}
	if native {
		var payeeCode hexutil.Bytes
		if err := rpc("eth_getCode", []any{route.Recipient, tag}, &payeeCode); err != nil {
			return b, err
		}
		if len(payeeCode) != 0 {
			return b, apperror.New(apperror.ServiceUnavailable, invalid("Base ETH redemption requires an EOA payee"))
		}
	}
	if err := rpc("eth_getBalance", []any{route.FeePayer, tag}, &b.sponsorBalance); err != nil {
		return b, err
	}
	var history baseFeeHistory
	if err := rpc("eth_feeHistory", []any{"0x1", node.block.Number.String(), []int{50}}, &history); err != nil {
		return b, err
	}
	b.execution, err = history.executionEstimate(node.block, route.referenceGas)
	if err != nil {
		return b, apperror.New(apperror.ServiceUnavailable, err)
	}
	if native {
		var balance hexutil.Big
		err = rpc("eth_getBalance", []any{wallet, tag}, &balance)
		b.balance = balance.ToInt()
	} else {
		b.balance, err = node.readWord(entry.asset.Contract, "0x"+balanceOfSelector+strings.Repeat("0", 24)+wallet[2:])
	}
	if err != nil {
		return b, err
	}
	b.dataFee, err = node.readWord(BaseGasPriceOracle, baseOracleCall("getL1FeeUpperBound(uint256)", big.NewInt(route.unsignedSize)))
	if err != nil {
		return b, err
	}
	b.operator, err = node.readWord(BaseGasPriceOracle, baseOracleCall("getOperatorFee(uint256)", big.NewInt(route.referenceGas)))
	return b, err
}

func baseOracleCall(signature string, argument *big.Int) string {
	return fmt.Sprintf("0x%x%064x", crypto.Keccak256([]byte(signature))[:4], argument)
}

func (b depositBook) baseExecutionWindow(asset string) time.Duration {
	if asset == BaseSepoliaETH {
		return b.baseETHWindow
	}
	if asset == baseusdc.AssetID {
		return b.baseUSDCWindow
	}
	return 0
}
