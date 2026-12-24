package chainassets

import (
	"bytes"
	"context"
	"errors"
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/shopspring/decimal"
)

func (s *Service) SupportsMerchantBase(asset string) bool {
	if s == nil {
		return false
	}
	r := s.quotes.base[asset]
	return r != nil && r.Recipient == r.FeePayer && s.quotes.baseExecutionWindow(asset) > 0
}

func (s *Service) PreviewMerchantBase(ctx context.Context, user int64, asset, order, usd, wallet string, includeChangeGas bool) (DepositPreview, error) {
	if order == "" || !s.SupportsMerchantBase(asset) {
		return DepositPreview{}, badTarget("merchant Base route unavailable")
	}
	return s.previewBasePayment(ctx, user, asset, depositAmount{usd: usd, merchantOrder: order}, wallet, includeChangeGas)
}

type CombinedBaseEstimate struct {
	Snapshot          DepositPreview
	Payment           MerchantBaseTerms
	Budgets           BaseGasAllowance
	InsufficientAsset bool
}

func (s *Service) EstimateCombinedBase(ctx context.Context, payer int64, asset, order, chainUSD, wallet string) (CombinedBaseEstimate, error) {
	var empty CombinedBaseEstimate
	if order == "" || !s.SupportsMerchantBase(asset) {
		return empty, badTarget("merchant Base route unavailable")
	}
	estimate, err := s.estimateBasePayment(ctx, payer, asset, depositAmount{usd: chainUSD, merchantOrder: order}, wallet, true)
	if err != nil {
		return empty, err
	}
	q := estimate.quote
	terms, err := q.MerchantBasePayment()
	if err != nil {
		return empty, err
	}
	budgets, err := q.baseGasBudgets(terms)
	if err != nil {
		return empty, err
	}
	return CombinedBaseEstimate{Snapshot: q, Payment: terms, Budgets: budgets, InsufficientAsset: estimate.insufficient}, nil
}

type MerchantBaseTerms struct {
	Principal, FeeCap          decimal.Decimal
	Decimals                   int32
	ethRate, assetRate, capETH decimal.Decimal
}

func merchantBaseTerms(q DepositPreview) (MerchantBaseTerms, error) {
	var m MerchantBaseTerms
	usd, e1 := decimal.NewFromString(q.TargetUSD)
	eth, e2 := decimal.NewFromString(q.GasUSDPerCoin)
	rate, e3 := decimal.NewFromString(q.USDPerCoin)
	cap, e4 := q.BaseFeeLimitWei()
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || !usd.IsPositive() || !eth.IsPositive() || !rate.IsPositive() {
		return m, errors.New("invalid merchant USD or Base fee terms")
	}
	route, err := baseExecutionTerms(q.AssetID)
	if err != nil {
		return m, err
	}
	if q.AssetID == BaseSepoliaETH && !rate.Equal(eth) {
		return m, errors.New("inconsistent native ETH rate")
	}
	m.Decimals = route.decimals
	m.ethRate, m.assetRate, m.capETH = eth, rate, decimal.NewFromBigInt(cap, -18)
	m.Principal, _ = merchantCoinAmounts(usd, decimal.Zero, rate, m.Decimals)
	m.FeeCap, _ = merchantCoinAmounts(m.capETH.Mul(eth), decimal.Zero, rate, m.Decimals)
	return m, nil
}

func (q DepositPreview) MerchantBasePayment() (MerchantBaseTerms, error) {
	m, err := merchantBaseTerms(q)
	if err != nil {
		return m, err
	}
	if q.MerchantOrderIdx == "" || q.Beneficiary != nil || q.FeePayer != q.Recipient || q.GasAssetID != BaseSepoliaETH || q.MaxGas != q.EstimatedGas || q.NetUSD != q.TargetUSD || m.Principal.Add(m.FeeCap).String() != q.PayQuantity || m.capETH.Mul(m.ethRate).String() != q.GasUSD {
		return m, errors.New("merchant Base payment differs from locked order")
	}
	return m, nil
}

// Settle with the original two rates. Separately rounded precollection can
// leave one atom of change even when the full ETH budget was used.
func (m MerchantBaseTerms) Settle(wei *big.Int) (fee, change, usd decimal.Decimal) {
	cost := decimal.Min(m.capETH, decimal.NewFromBigInt(wei, -18)).Mul(m.ethRate)
	fee, _ = cost.QuoRem(m.assetRate, m.Decimals)
	return fee, m.FeeCap.Sub(fee), fee.Mul(m.assetRate)
}

// FeeDifference separates a cost outside the original ETH cap from the
// sub-atom remainder when the authorized fee is converted to the payment coin.
func (m MerchantBaseTerms) FeeDifference(wei *big.Int) (outsideWei, roundingUSD decimal.Decimal) {
	actual := decimal.NewFromBigInt(wei, -18)
	_, _, chargedUSD := m.Settle(wei)
	return decimal.Max(decimal.Zero, actual.Sub(m.capETH)).Shift(18), decimal.Min(actual, m.capETH).Mul(m.ethRate).Sub(chargedUSD)
}

// Build the exact return transfer to the original wallet under a separate platform ETH budget.
func (s *Service) MerchantBaseChangeEnvelope(ctx context.Context, asset, from, to string, atoms, maxFee *big.Int) (*types.DynamicFeeTx, time.Time, error) {
	return s.baseChangeEnvelope(ctx, asset, from, to, atoms, maxFee, false)
}

func (s *Service) BaseSurplusEnvelope(ctx context.Context, asset, from, to string, atoms, maxFee *big.Int) (*types.DynamicFeeTx, time.Time, error) {
	return s.baseChangeEnvelope(ctx, asset, from, to, atoms, maxFee, true)
}

func (s *Service) baseChangeEnvelope(ctx context.Context, asset, from, to string, atoms, maxFee *big.Int, surplus bool) (*types.DynamicFeeTx, time.Time, error) {
	if atoms == nil || atoms.Sign() <= 0 || maxFee == nil || maxFee.Sign() <= 0 {
		return nil, time.Time{}, errors.New("positive refund and platform budget required")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	n, err := s.currentBaseFeeBlock(ctx, Network{ID: BaseSepolia, Family: Base, Testnet: true})
	if err != nil {
		return nil, time.Time{}, err
	}
	if surplus {
		required := maxFee
		if asset == BaseSepoliaETH {
			required = new(big.Int).Add(atoms, maxFee)
		}
		if err = n.checkWithdrawalWallets(from, to, required); err != nil {
			return nil, time.Time{}, err
		}
	}
	sim, err := n.simulateChange(asset, from, to, atoms, false)
	if err != nil {
		return nil, time.Time{}, err
	}
	if err = sim.limitFee(maxFee); err != nil {
		return nil, time.Time{}, err
	}
	pending, err := s.PendingBaseNonce(ctx, from)
	if err != nil {
		return nil, time.Time{}, err
	}
	if pending != sim.tx.Nonce {
		return nil, time.Time{}, errors.New("refund sender has pending transaction")
	}
	return sim.tx, n.block.expiresAt(), nil
}

type baseChangeSimulation struct {
	tx                       *types.DynamicFeeTx
	gasUsed                  uint64
	next, l1Budget, operator *big.Int
}

func (sim baseChangeSimulation) limitFee(maxFee *big.Int) error {
	// The signed return is immutable. Leave room for L1 to rise between
	// signing and the broadcast check, without increasing the user's limit.
	needed := new(big.Int).Add(sim.next, sim.tx.GasTipCap)
	needed.Mul(needed, new(big.Int).SetUint64(sim.tx.Gas))
	needed.Add(needed, sim.l1Budget).Add(needed, sim.operator)
	spare := new(big.Int).Sub(maxFee, needed)
	if spare.Sign() < 0 {
		return ErrBaseWithdrawalTermsChanged
	}
	// Keep at least half the spare for L2, and at most one extra L1 estimate.
	buffer := spare.Rsh(spare, 1)
	if buffer.Cmp(sim.l1Budget) > 0 {
		buffer = sim.l1Budget
	}
	l1 := new(big.Int).Add(sim.l1Budget, buffer)
	return limitBaseWithdrawalFee(sim.tx, sim.next, l1, sim.operator, decimal.NewFromBigInt(maxFee, 0))
}

// Both quote and execution simulate a return to the original payer. At quote
// time the largest possible change is the fee precollected in the payment coin.
func (n baseFeeSnapshot) simulateChange(asset, from, to string, atoms *big.Int, emptiesUSDC bool) (baseChangeSimulation, error) {
	target := to
	if asset == baseusdc.AssetID {
		target = baseusdc.SepoliaContract
	} else if asset != BaseSepoliaETH {
		return baseChangeSimulation{}, errors.New("unsupported merchant change asset")
	}
	tx, next, err := n.withdrawalEnvelope(from, target)
	if err != nil {
		return baseChangeSimulation{}, err
	}
	tx.Value = atoms
	if asset == baseusdc.AssetID {
		tx.Value = new(big.Int)
		tx.Data = baseusdc.TransferData(common.HexToAddress(to), atoms)
	}
	var gas uint64
	if emptiesUSDC {
		// A payment spending the last USDC atom leaves a zero balance
		// before change is sent. Simulate the more expensive return leg.
		gas, err = n.usdcGasAtBalance(from, to, tx, common.Hash{})
	} else {
		gas, err = n.estimateWithdrawalGas(from, tx)
	}
	if err != nil {
		return baseChangeSimulation{}, err
	}
	if gas > math.MaxUint64-gas/10 {
		return baseChangeSimulation{}, errors.New("refund gas limit overflow")
	}
	tx.Gas = gas + gas/10
	var result hexutil.Bytes
	if err = n.rpc("eth_call", []any{withdrawalCall(from, tx), n.tag}, &result); err != nil {
		return baseChangeSimulation{}, err
	}
	if (asset == baseusdc.AssetID && !bytes.Equal(result, common.LeftPadBytes([]byte{1}, 32))) || (asset == BaseSepoliaETH && len(result) != 0) {
		return baseChangeSimulation{}, errors.New("refund transfer simulation failed")
	}
	l1, err := n.withdrawalL1Budget(tx)
	if err != nil {
		return baseChangeSimulation{}, err
	}
	op, err := n.readWord(BaseGasPriceOracle, baseOracleCall("getOperatorFee(uint256)", new(big.Int).SetUint64(tx.Gas)))
	if err != nil {
		return baseChangeSimulation{}, err
	}
	return baseChangeSimulation{tx: tx, gasUsed: gas, next: next, l1Budget: l1, operator: op}, nil
}

type BaseChangeGasQuote struct {
	EstimateETH, BudgetETH, EstimateUSD, BudgetUSD string
}

func (n baseFeeSnapshot) merchantChangeQuote(q DepositPreview, terms MerchantBaseTerms, walletBalance *big.Int) (*BaseChangeGasQuote, error) {
	atoms := terms.FeeCap.Shift(terms.Decimals).BigInt()
	if atoms.Sign() <= 0 || atoms.BitLen() > 256 {
		return nil, errors.New("invalid prospective change quantity")
	}
	emptiesUSDC := q.AssetID == baseusdc.AssetID && terms.Principal.Add(terms.FeeCap).Shift(terms.Decimals).BigInt().Cmp(walletBalance) == 0
	sim, err := n.simulateChange(q.AssetID, q.FeePayer, q.WalletAddress, atoms, emptiesUSDC)
	if err != nil {
		return nil, err
	}
	return n.baseReturnCost(sim, terms.ethRate)
}

func (n baseFeeSnapshot) baseReturnCost(sim baseChangeSimulation, rate decimal.Decimal) (*BaseChangeGasQuote, error) {
	l1, err := n.withdrawalL1Estimate(sim.tx)
	if err != nil {
		return nil, err
	}
	operatorEstimate, err := n.readWord(BaseGasPriceOracle, baseOracleCall("getOperatorFee(uint256)", new(big.Int).SetUint64(sim.gasUsed)))
	if err != nil {
		return nil, err
	}
	l2 := new(big.Int).Add(sim.next, sim.tx.GasTipCap)
	l2.Mul(l2, new(big.Int).SetUint64(sim.gasUsed))
	estimate := new(big.Int).Add(l2, l1)
	estimate.Add(estimate, operatorEstimate)
	budget := sim.budget()
	if estimate.Cmp(budget) > 0 || budget.BitLen() > 256 || budget.Sign() <= 0 {
		return nil, errors.New("Base change fee outside quoted budget")
	}
	estimatedETH, budgetETH := decimal.NewFromBigInt(estimate, -18), decimal.NewFromBigInt(budget, -18)
	return &BaseChangeGasQuote{EstimateETH: estimatedETH.String(), BudgetETH: budgetETH.String(), EstimateUSD: estimatedETH.Mul(rate).String(), BudgetUSD: budgetETH.Mul(rate).String()}, nil
}

func (s *Service) MerchantBaseNonceUsed(ctx context.Context, q DepositPreview, blockHash string) (bool, error) {
	if q.MerchantOrderIdx == "" {
		return false, errors.New("merchant collection required")
	}
	return s.BaseAuthorizationUsed(ctx, q, blockHash)
}

// The two independent ceilings use the same locked ETH/USD price. The change
// budget applies to all normal attempts combined, including failed attempts.
type BaseGasAllowance struct {
	PaymentWei, ChangeWei          *big.Int
	PaymentUSD, ChangeUSD, ETHRate decimal.Decimal
}

type BaseGasConsent struct{ PaymentUSD, ChangeUSD string }

func (q DepositPreview) BaseGasBudgets() (BaseGasAllowance, error) {
	terms, err := q.MerchantBasePayment()
	if err != nil {
		return BaseGasAllowance{}, err
	}
	return q.baseGasBudgets(terms)
}

func (q DepositPreview) baseGasBudgets(terms MerchantBaseTerms) (BaseGasAllowance, error) {
	var empty BaseGasAllowance
	if q.BaseChangeGas == nil {
		return empty, errors.New("missing merchant Base change terms")
	}
	change, err := decimal.NewFromString(q.BaseChangeGas.BudgetETH)
	estimate, e := decimal.NewFromString(q.BaseChangeGas.EstimateETH)
	wei := change.Shift(18)
	if err != nil || e != nil || !estimate.IsPositive() || estimate.GreaterThan(change) || !wei.IsInteger() || wei.BigInt().BitLen() > 256 ||
		estimate.Mul(terms.ethRate).String() != q.BaseChangeGas.EstimateUSD || change.Mul(terms.ethRate).String() != q.BaseChangeGas.BudgetUSD {
		return empty, errors.New("invalid Base change fee budget")
	}
	usd, _ := accounts.Lookup(accounts.KindUSD)
	a := BaseGasAllowance{PaymentWei: terms.capETH.Shift(18).BigInt(), ChangeWei: wei.BigInt(), PaymentUSD: terms.capETH.Mul(terms.ethRate).Truncate(usd.Scale), ChangeUSD: change.Mul(terms.ethRate).Truncate(usd.Scale), ETHRate: terms.ethRate}
	if err := usd.ValidateBalances(a.PaymentUSD, a.ChangeUSD); err != nil {
		return empty, err
	}
	return a, nil
}

// Check the original signed envelope against its remaining order budget before
// every broadcast. L1 and operator fees can change after the refund was signed.
func (s *Service) CheckBaseChangeBudget(ctx context.Context, tx *types.Transaction, from string, cap *big.Int) error {
	return s.checkBaseChangeBudget(ctx, tx, from, cap, false)
}
func (s *Service) checkBaseChangeBudget(ctx context.Context, tx *types.Transaction, from string, cap *big.Int, surplus bool) error {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	n, err := s.currentBaseFeeBlock(ctx, Network{ID: BaseSepolia, Family: Base, Testnet: true})
	if err != nil {
		return err
	}
	if surplus {
		recipient := *tx.To()
		if len(tx.Data()) > 0 {
			wallet, _, ok := baseusdc.ParseTransfer(tx)
			if !ok {
				return ErrBaseWithdrawalTermsChanged
			}
			recipient = wallet
		}
		if err = n.checkWithdrawalWallets(from, strings.ToLower(recipient.Hex()), new(big.Int).Add(tx.Value(), cap)); err != nil {
			return err
		}
	}
	if n.block.BaseFeePerGas.ToInt().Cmp(tx.GasFeeCap()) > 0 {
		return ErrBaseWithdrawalTermsChanged
	}
	wire := &types.DynamicFeeTx{ChainID: tx.ChainId(), Nonce: tx.Nonce(), Gas: tx.Gas(), GasFeeCap: tx.GasFeeCap(), GasTipCap: tx.GasTipCap(), To: tx.To(), Value: tx.Value(), Data: tx.Data(), AccessList: tx.AccessList()}
	l1, err := n.withdrawalL1Budget(wire)
	if err != nil {
		return err
	}
	units := new(big.Int).SetUint64(tx.Gas())
	op, err := n.readWord(BaseGasPriceOracle, baseOracleCall("getOperatorFee(uint256)", units))
	if err != nil {
		return err
	}
	cost := new(big.Int).Mul(units, tx.GasFeeCap())
	cost.Add(cost, l1).Add(cost, op)
	if cost.Cmp(cap) > 0 {
		return ErrBaseWithdrawalTermsChanged
	}
	var result hexutil.Bytes
	if err = n.rpc("eth_call", []any{withdrawalCall(from, wire), n.tag}, &result); err != nil {
		return err
	}
	if len(wire.Data) == 0 && len(result) != 0 || len(wire.Data) > 0 && !bytes.Equal(result, common.LeftPadBytes([]byte{1}, 32)) {
		return errors.New("signed refund simulation failed")
	}
	return nil
}

func (s *Service) CombinedBaseOffer(e CombinedBaseEstimate, balance string, expires int64) (DepositPreview, error) {
	q := e.Snapshot
	if e.InsufficientAsset || !IsBaseWithdrawalAsset(q.AssetID) || !s.SupportsMerchantBase(q.AssetID) || expires > q.ExpiresAt || expires <= time.Now().UnixMilli() {
		return DepositPreview{}, apperror.New(apperror.Conflict, nil)
	}
	q.ExpiresAt = expires
	q.CombinedBalanceUSD = balance
	q.BasePaymentCapUSD = e.Budgets.PaymentUSD.StringFixed(2)
	q.BaseChangeCapUSD = e.Budgets.ChangeUSD.StringFixed(2)
	return s.basePaymentTerms(q)
}

// Recheck the original wallet and the exact asset requirement before taking SQL locks.
// Signed calldata and live network costs are checked again at admission.
func (s *Service) CheckCombinedBase(ctx context.Context, user int64, q DepositPreview) error {
	if !IsBaseWithdrawalAsset(q.AssetID) || !s.SupportsMerchantBase(q.AssetID) || q.Recipient != s.quotes.base[q.AssetID].Recipient || s.limiter == nil {
		return apperror.New(apperror.Unprocessable, nil)
	}
	a, err := q.BaseAuthorization()
	if err != nil {
		return err
	}
	if err = s.limiter.Allow(ctx, user); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	n, err := s.currentBaseFeeBlock(ctx, s.quotes.assets[q.AssetID].network)
	if err != nil {
		return err
	}
	if q.AssetID == baseusdc.AssetID {
		if err := n.checkBaseSource(q.WalletAddress, false); err != nil {
			return err
		}
		balance, err := n.usdcBalance(q.WalletAddress)
		if err != nil {
			return err
		}
		if balance.Cmp(a.Amount) < 0 {
			return apperror.New(apperror.InsufficientBalance, nil)
		}
		// Emptying the wallet can increase the cost of sending change back to it.
		if balance.Cmp(a.Amount) == 0 {
			terms, err := q.MerchantBasePayment()
			if err != nil {
				return err
			}
			caps, err := q.baseGasBudgets(terms)
			if err != nil {
				return err
			}
			sim, err := n.simulateChange(q.AssetID, q.FeePayer, q.WalletAddress, terms.FeeCap.Shift(terms.Decimals).BigInt(), true)
			if err != nil {
				return err
			}
			if sim.budget().Cmp(caps.ChangeWei) > 0 {
				return apperror.New(apperror.Conflict, ErrBaseWithdrawalTermsChanged)
			}
		}
		return nil
	}
	if err = s.checkNativeDepositAccounts(ctx, q, n.tag); err != nil {
		return err
	}
	var funds hexutil.Big
	if err = n.rpc("eth_getBalance", []any{q.WalletAddress, n.tag}, &funds); err != nil {
		return err
	}
	if funds.ToInt().Cmp(a.Amount) < 0 {
		return apperror.New(apperror.InsufficientBalance, nil)
	}
	return nil
}

// The independent receipt has its own fee quote and exchange rate.
type BaseReturnQuote struct {
	Rate, USD decimal.Decimal
	Wei       string
	Expires   time.Time
}

func (s *Service) QuoteBaseReturn(ctx context.Context, user int64, asset, from, to, amount string) (BaseReturnQuote, error) {
	var out BaseReturnQuote
	if !s.SupportsMerchantBase(asset) || s.limiter == nil || !strings.EqualFold(from, s.quotes.base[asset].FeePayer) {
		return out, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return out, err
	}
	atoms, ok := new(big.Int).SetString(amount, 10)
	if !ok || atoms.Sign() <= 0 || atoms.BitLen() > 256 {
		return out, errors.New("invalid independent Base receipt")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	prices, err := s.depositPrices(ctx, BaseSepoliaETH, time.Now())
	if err != nil {
		return out, err
	}
	n, err := s.currentBaseFeeBlock(ctx, s.quotes.assets[BaseSepoliaETH].network)
	if err != nil {
		return out, err
	}
	sim, err := n.simulateChange(asset, from, to, atoms, false)
	if err != nil {
		return out, err
	}
	budget := sim.budget()
	if budget.Sign() <= 0 || budget.BitLen() > 256 {
		return out, errors.New("invalid Base return fee")
	}
	expires := n.block.expiresAt()
	if prices.until.Before(expires) {
		expires = prices.until
	}
	return BaseReturnQuote{Rate: prices.native, USD: decimal.NewFromBigInt(budget, -18).Mul(prices.native).Truncate(2), Wei: budget.String(), Expires: expires}, nil
}

func (sim baseChangeSimulation) budget() *big.Int {
	budget := new(big.Int).Mul(sim.tx.GasFeeCap, new(big.Int).SetUint64(sim.tx.Gas))
	budget.Add(budget, sim.l1Budget).Add(budget, sim.operator)
	return budget
}
