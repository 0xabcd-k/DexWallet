package chainassets

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/shopspring/decimal"
)

// BaseETHWithdrawalQuote describes an unsigned direct transfer on Base Sepolia.
// The fee budget caps what the user authorizes, not the cost charged by the chain.
type BaseETHWithdrawalQuote struct {
	Sender            string          `json:"sender"`
	Recipient         string          `json:"recipient"`
	TotalUSD          decimal.Decimal `json:"totalUsd"`
	USDPerETH         decimal.Decimal `json:"usdPerEth"`
	NetWei            decimal.Decimal `json:"netWei"`
	EstimatedFeeWei   decimal.Decimal `json:"estimatedFeeWei"`
	FeeBudgetWei      decimal.Decimal `json:"feeBudgetWei"`
	L2EstimateWei     decimal.Decimal `json:"l2EstimateWei"`
	L1EstimateWei     decimal.Decimal `json:"l1EstimateWei"`
	L1BudgetWei       decimal.Decimal `json:"l1BudgetWei"`
	OperatorWei       decimal.Decimal `json:"operatorWei"`
	MaxFeePerGas      decimal.Decimal `json:"maxFeePerGas"`
	PriorityFeePerGas decimal.Decimal `json:"priorityFeePerGas"`
	Nonce             uint64          `json:"nonce"`
	GasLimit          uint64          `json:"gasLimit"`
	BlockNumber       uint64          `json:"blockNumber"`
	BlockHash         string          `json:"blockHash"`
	RateSource        string          `json:"rateSource"`
	RateVersion       string          `json:"rateVersion"`
	ExpiresAt         time.Time       `json:"expiresAt"`
}

func CheckBaseWithdrawalTreasury(sender string) error {
	from, err := NormalizeBaseAddress(sender)
	if err != nil || common.HexToAddress(from) == (common.Address{}) {
		return badTarget("invalid Base treasury")
	}
	return nil
}

// QuoteBaseETHWithdrawal simulates the quoted value with the same empty calldata,
// access list and fee caps as the type-2 payout. It never reserves a nonce.
func (s *Service) QuoteBaseETHWithdrawal(ctx context.Context, user int64, sender, recipient string, totalUSD decimal.Decimal) (BaseETHWithdrawalQuote, error) {
	return s.quoteBaseETHWithdrawal(ctx, user, sender, recipient, totalUSD, nil)
}

var errBaseWithdrawalRecipientCode = errors.New("unverified Base recipient code")

var ErrBaseWithdrawalTermsChanged = errors.New("Base withdrawal needs a new quote")

// CheckBaseETHWithdrawal simulates the exact original net amount before signing.
func (s *Service) CheckBaseETHWithdrawal(ctx context.Context, user int64, original BaseETHWithdrawalQuote) (BaseETHWithdrawalQuote, error) {
	return s.quoteBaseETHWithdrawal(ctx, user, original.Sender, original.Recipient, original.TotalUSD, &original)
}
func (s *Service) baseWithdrawalAddresses(ctx context.Context, user int64, sender, recipient string, totalUSD decimal.Decimal) (string, string, error) {
	if err := CheckBaseWithdrawalTreasury(sender); err != nil {
		return "", "", err
	}
	from := strings.ToLower(sender)
	to, err := NormalizeBaseAddress(recipient)
	if err != nil || common.HexToAddress(to) == (common.Address{}) || to == from {
		return "", "", badTarget("expected a different Base receiving wallet")
	}
	if !totalUSD.IsPositive() || !totalUSD.Truncate(2).Equal(totalUSD) {
		return "", "", badTarget("expected positive USD to cents")
	}
	if s.limiter == nil {
		return "", "", apperror.New(apperror.ServiceUnavailable, fmt.Errorf("withdrawal quote limiter not configured"))
	}
	if err = s.limiter.Allow(ctx, user); err != nil {
		return "", "", err
	}
	return from, to, nil
}

func (s *Service) quoteBaseETHWithdrawal(ctx context.Context, user int64, sender, recipient string, totalUSD decimal.Decimal, original *BaseETHWithdrawalQuote) (BaseETHWithdrawalQuote, error) {
	var empty BaseETHWithdrawalQuote
	from, to, err := s.baseWithdrawalAddresses(ctx, user, sender, recipient, totalUSD)
	if err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	prices, err := s.depositPrices(ctx, BaseSepoliaETH, time.Now())
	if err != nil {
		return empty, err
	}
	if original != nil && (!original.USDPerETH.Equal(prices.pay) || original.RateSource != prices.source) {
		return empty, ErrBaseWithdrawalTermsChanged
	}
	gross, _ := totalUSD.Shift(18).QuoRem(prices.pay, 0)
	if !gross.IsPositive() || gross.BigInt().BitLen() > 256 {
		return empty, badTarget("unsupported ETH withdrawal amount")
	}
	n, err := s.currentBaseFeeBlock(ctx, s.quotes.assets[BaseSepoliaETH].network)
	if err != nil {
		return empty, err
	}
	if err := n.checkWithdrawalWallets(from, to, gross.BigInt()); err != nil {
		if original != nil && errors.Is(err, errBaseWithdrawalRecipientCode) {
			return empty, ErrBaseWithdrawalTermsChanged
		}
		return empty, err
	}
	tx, next, err := n.withdrawalEnvelope(from, to)
	if err != nil {
		return empty, err
	}
	gas, err := n.estimateWithdrawalGas(from, tx)
	if err != nil {
		return empty, err
	}
	tx.Gas = gas
	tx.Value = gross.BigInt()
	l1Budget, err := n.withdrawalL1Budget(tx)
	if err != nil {
		return empty, err
	}
	gasUnits := new(big.Int).SetUint64(gas)
	operator, err := n.readWord(BaseGasPriceOracle, baseOracleCall("getOperatorFee(uint256)", gasUnits))
	if err != nil {
		return empty, err
	}
	if original != nil {
		if err := limitBaseWithdrawalFee(tx, next, l1Budget, operator, original.FeeBudgetWei); err != nil {
			return empty, err
		}
	}
	budget := new(big.Int).Mul(tx.GasFeeCap, gasUnits)
	budget.Add(budget, l1Budget).Add(budget, operator)
	tx.Value = new(big.Int).Sub(gross.BigInt(), budget)
	if original != nil {
		tx.Value = original.NetWei.BigInt()
	}
	if tx.Value.Sign() <= 0 {
		return empty, apperror.New(apperror.WithdrawalBudgetTooLow, fmt.Errorf("network fee budget exhausts the ETH withdrawal"))
	}
	exact, err := n.estimateWithdrawalGas(from, tx)
	if err != nil {
		return empty, err
	}
	if exact != gas {
		return empty, apperror.New(apperror.Conflict, fmt.Errorf("recipient gas estimate changes at quoted value"))
	}
	l1Estimate, err := n.withdrawalL1Estimate(tx)
	if err != nil {
		return empty, err
	}
	if l1Estimate.Cmp(l1Budget) > 0 {
		return empty, apperror.New(apperror.Conflict, fmt.Errorf("L1 data estimate exceeds budget"))
	}
	l2Estimate := new(big.Int).Add(next, tx.GasTipCap)
	l2Estimate.Mul(l2Estimate, gasUnits)
	estimated := new(big.Int).Add(l2Estimate, l1Estimate)
	estimated.Add(estimated, operator)
	expires := n.block.expiresAt()
	if prices.until.Before(expires) {
		expires = prices.until
	}
	if !expires.After(time.Now()) {
		return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("expired Base withdrawal quote"))
	}
	if original != nil {
		pending, err := s.PendingBaseNonce(ctx, from)
		if err != nil {
			return empty, err
		}
		if tx.Nonce != pending {
			return empty, apperror.New(apperror.Conflict, fmt.Errorf("Base treasury already has a pending transaction"))
		}
	}
	wei := func(v *big.Int) decimal.Decimal { return decimal.NewFromBigInt(v, 0) }
	return BaseETHWithdrawalQuote{
		Sender: from, Recipient: to, TotalUSD: totalUSD, USDPerETH: prices.pay, NetWei: wei(tx.Value),
		EstimatedFeeWei: wei(estimated), FeeBudgetWei: wei(budget),
		L2EstimateWei: wei(l2Estimate), L1EstimateWei: wei(l1Estimate), L1BudgetWei: wei(l1Budget), OperatorWei: wei(operator),
		Nonce: tx.Nonce, GasLimit: gas, MaxFeePerGas: wei(tx.GasFeeCap), PriorityFeePerGas: wei(tx.GasTipCap),
		BlockNumber: uint64(n.block.Number), BlockHash: n.block.Hash.Hex(), RateSource: prices.source, RateVersion: prices.version, ExpiresAt: expires.UTC(),
	}, nil
}

func (n baseFeeSnapshot) checkWithdrawalWallets(from, to string, gross *big.Int) error {
	var balance hexutil.Big
	if err := n.rpc("eth_getBalance", []any{from, n.tag}, &balance); err != nil {
		return err
	}
	if balance.ToInt().Cmp(gross) < 0 {
		return apperror.New(apperror.ServiceUnavailable, fmt.Errorf("Base treasury cannot cover payout and fee budget"))
	}
	var payerCode hexutil.Bytes
	if err := n.rpc("eth_getCode", []any{from, n.tag}, &payerCode); err != nil {
		return err
	}
	if len(payerCode) != 0 {
		return apperror.New(apperror.ServiceUnavailable, fmt.Errorf("Base treasury must be an EOA"))
	}
	var receiverCode hexutil.Bytes
	if err := n.rpc("eth_getCode", []any{to, n.tag}, &receiverCode); err != nil {
		return err
	}
	if len(receiverCode) != 0 && receiverCode.String() != baseTestedDelegation {
		return apperror.New(apperror.InvalidArgument, errBaseWithdrawalRecipientCode)
	}
	return nil
}

func (n baseFeeSnapshot) withdrawalEnvelope(from, to string) (*types.DynamicFeeTx, *big.Int, error) {
	var history baseFeeHistory
	if err := n.rpc("eth_feeHistory", []any{"0x1", n.block.Number.String(), []int{50}}, &history); err != nil {
		return nil, nil, err
	}
	next, priority, err := history.prices(n.block)
	if err != nil {
		return nil, nil, apperror.New(apperror.ServiceUnavailable, err)
	}
	// A local test quotation allows another base fee of headroom before re-quotation.
	cap := new(big.Int).Add(new(big.Int).Lsh(next, 1), priority)
	if cap.BitLen() > 256 {
		return nil, nil, apperror.New(apperror.ServiceUnavailable, invalid("Base fee cap overflow"))
	}
	var nonce hexutil.Uint64
	if err := n.rpc("eth_getTransactionCount", []any{from, n.tag}, &nonce); err != nil {
		return nil, nil, err
	}
	destination := common.HexToAddress(to)
	tx := &types.DynamicFeeTx{ChainID: big.NewInt(BaseSepoliaChainID), Nonce: uint64(nonce), GasFeeCap: cap, GasTipCap: priority, To: &destination, Value: big.NewInt(1)}
	return tx, next, nil
}

func (n baseFeeSnapshot) estimateWithdrawalGas(from string, tx *types.DynamicFeeTx) (uint64, error) {
	var gas hexutil.Uint64
	msg := withdrawalCall(from, tx)
	if err := n.rpc("eth_estimateGas", []any{msg, n.tag}, &gas); err != nil {
		return 0, err
	}
	if uint64(gas) < params.TxGas {
		return 0, apperror.New(apperror.ServiceUnavailable, invalid("incomplete Base transfer gas estimate"))
	}
	return uint64(gas), nil
}

func withdrawalCall(from string, tx *types.DynamicFeeTx) map[string]string {
	msg := map[string]string{"from": from, "to": tx.To.Hex(), "value": hexutil.EncodeBig(tx.Value), "maxFeePerGas": hexutil.EncodeBig(tx.GasFeeCap), "maxPriorityFeePerGas": hexutil.EncodeBig(tx.GasTipCap), "data": hexutil.Encode(tx.Data)}
	if tx.Gas > 0 {
		msg["gas"] = hexutil.EncodeUint64(tx.Gas)
	}
	return msg
}

func (n baseFeeSnapshot) withdrawalL1Budget(tx *types.DynamicFeeTx) (*big.Int, error) {
	raw, err := unsignedBaseWithdrawal(tx)
	if err != nil {
		return nil, err
	}
	return n.readWord(BaseGasPriceOracle, baseOracleCall("getL1FeeUpperBound(uint256)", big.NewInt(int64(len(raw)))))
}

func (n baseFeeSnapshot) withdrawalL1Estimate(tx *types.DynamicFeeTx) (*big.Int, error) {
	raw, err := unsignedBaseWithdrawal(tx)
	if err != nil {
		return nil, err
	}
	data, err := baseL1FeeInput(raw)
	if err != nil {
		return nil, err
	}
	return n.readWord(BaseGasPriceOracle, data)
}

func unsignedBaseWithdrawal(tx *types.DynamicFeeTx) ([]byte, error) {
	encoded, err := rlp.EncodeToBytes([]any{tx.ChainID, tx.Nonce, tx.GasTipCap, tx.GasFeeCap, tx.Gas, tx.To, tx.Value, tx.Data, tx.AccessList})
	if err != nil {
		return nil, err
	}
	return append([]byte{types.DynamicFeeTxType}, encoded...), nil
}
func baseL1FeeInput(unsigned []byte) (string, error) {
	bytesType, err := abi.NewType("bytes", "", nil)
	if err != nil {
		return "", err
	}
	args, err := (abi.Arguments{{Type: bytesType}}).Pack(unsigned)
	if err != nil {
		return "", err
	}
	return hexutil.Encode(append(crypto.Keccak256([]byte("getL1Fee(bytes)"))[:4], args...)), nil
}

// Reserve L1 and operator costs before assigning the affordable execution fee cap.
func limitBaseWithdrawalFee(tx *types.DynamicFeeTx, next, l1Budget, operator *big.Int, budget decimal.Decimal) error {
	available := new(big.Int).Sub(budget.BigInt(), l1Budget)
	available.Sub(available, operator)
	affordable := new(big.Int).Quo(available, new(big.Int).SetUint64(tx.Gas))
	if affordable.Cmp(new(big.Int).Add(next, tx.GasTipCap)) < 0 {
		return ErrBaseWithdrawalTermsChanged
	}
	if affordable.Cmp(tx.GasFeeCap) < 0 {
		tx.GasFeeCap = affordable
	}
	return nil
}

// BaseSettlementTerms fixes the approved transfer in the asset's smallest
// units. The fee and any first-receipt premium are always denominated in wei.
type BaseSettlementTerms struct {
	AssetID, Sender, Recipient              string
	NetAtoms, FeeCapWei, FirstReceiptFeeWei decimal.Decimal
}

type BaseSettlementPlan struct {
	Nonce, GasLimit                               uint64
	MaxFeePerGas, PriorityFeePerGas, FeeBudgetWei decimal.Decimal
	ExpiresAt                                     time.Time
}

// CheckBaseSettlement uses the current block only for execution and inventory.
// Changing either USD price requires a newly accepted quote.
func (s *Service) CheckBaseSettlement(ctx context.Context, terms BaseSettlementTerms) (BaseSettlementPlan, error) {
	var q BaseSettlementPlan
	from, to := terms.Sender, terms.Recipient
	if !IsBaseWithdrawalAsset(terms.AssetID) || !terms.NetAtoms.IsPositive() || !terms.FeeCapWei.IsPositive() ||
		from == to || CheckBaseWithdrawalTreasury(from) != nil || CheckBaseWithdrawalTreasury(to) != nil {
		return q, ErrBaseWithdrawalTermsChanged
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	n, err := s.currentBaseFeeBlock(ctx, Network{ID: BaseSepolia, Family: Base, Testnet: true})
	if err != nil {
		return q, err
	}
	if terms.AssetID == BaseSepoliaETH {
		q, err = n.ethSettlementPlan(from, to, terms.NetAtoms, terms.FeeCapWei)
	} else {
		original := BaseUSDCWithdrawalQuote{NetAtoms: terms.NetAtoms, FeeBudgetWei: terms.FeeCapWei, FirstReceiptFeeWei: terms.FirstReceiptFeeWei}
		var checked BaseUSDCWithdrawalQuote
		checked, err = n.quoteUSDCWithdrawal(from, to, decimal.Zero, depositPrices{until: n.block.expiresAt()}, &original)
		q = BaseSettlementPlan{Nonce: checked.Nonce, GasLimit: checked.GasLimit, FeeBudgetWei: checked.FeeBudgetWei,
			MaxFeePerGas: checked.MaxFeePerGas, PriorityFeePerGas: checked.PriorityFeePerGas, ExpiresAt: checked.ExpiresAt}
	}
	if err != nil {
		return q, err
	}
	pending, err := s.PendingBaseNonce(ctx, from)
	if err != nil {
		return q, err
	}
	if pending != q.Nonce || !time.Now().Before(q.ExpiresAt) {
		return q, ErrBaseWithdrawalTermsChanged
	}
	return q, nil
}

func (n baseFeeSnapshot) ethSettlementPlan(from, to string, net, cap decimal.Decimal) (BaseSettlementPlan, error) {
	var q BaseSettlementPlan
	if err := n.checkWithdrawalWallets(from, to, net.Add(cap).BigInt()); err != nil {
		return q, err
	}
	tx, next, err := n.withdrawalEnvelope(from, to)
	if err != nil {
		return q, err
	}
	tx.Value = net.BigInt()
	tx.Gas, err = n.estimateWithdrawalGas(from, tx)
	if err != nil {
		return q, err
	}
	l1, err := n.withdrawalL1Budget(tx)
	if err != nil {
		return q, err
	}
	op, err := n.readWord(BaseGasPriceOracle, baseOracleCall("getOperatorFee(uint256)", new(big.Int).SetUint64(tx.Gas)))
	if err != nil {
		return q, err
	}
	sim := baseChangeSimulation{tx: tx, next: next, l1Budget: l1, operator: op, gasUsed: tx.Gas}
	if err = sim.limitFee(cap.BigInt()); err != nil {
		return q, err
	}
	return BaseSettlementPlan{Nonce: tx.Nonce, GasLimit: tx.Gas,
		MaxFeePerGas: decimal.NewFromBigInt(tx.GasFeeCap, 0), PriorityFeePerGas: decimal.NewFromBigInt(tx.GasTipCap, 0),
		FeeBudgetWei: decimal.NewFromBigInt(sim.budget(), 0), ExpiresAt: n.block.expiresAt()}, nil
}
