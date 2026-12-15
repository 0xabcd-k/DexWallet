package chainassets

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/shopspring/decimal"
)

// BaseUSDCWithdrawalQuote uses token atoms for delivery and wei for all network costs.
type BaseUSDCWithdrawalQuote struct {
	FirstReceiptFeeWei                                     decimal.Decimal
	Sender, Recipient                                      string
	TotalUSD, USDPerUSDC, USDPerETH                        decimal.Decimal
	NetAtoms, EstimatedFeeWei, FeeBudgetWei                decimal.Decimal
	L2EstimateWei, L1EstimateWei, L1BudgetWei, OperatorWei decimal.Decimal
	MaxFeePerGas, PriorityFeePerGas                        decimal.Decimal
	Nonce                                                  uint64
	GasLimit                                               uint64
	BlockHash                                              string
	BlockNumber                                            uint64
	RateSource, RateVersion                                string
	ExpiresAt                                              time.Time
}

func (s *Service) QuoteBaseUSDCWithdrawal(ctx context.Context, user int64, sender, recipient string, totalUSD decimal.Decimal) (BaseUSDCWithdrawalQuote, error) {
	return s.baseUSDCWithdrawal(ctx, user, sender, recipient, totalUSD, nil)
}

func IsBaseWithdrawalAsset(id string) bool { return id == BaseSepoliaETH || id == baseusdc.AssetID }

func (s *Service) CheckBaseUSDCWithdrawal(ctx context.Context, user int64, original BaseUSDCWithdrawalQuote) (BaseUSDCWithdrawalQuote, error) {
	return s.baseUSDCWithdrawal(ctx, user, original.Sender, original.Recipient, original.TotalUSD, &original)
}

func (s *Service) baseUSDCWithdrawal(ctx context.Context, user int64, sender, recipient string, totalUSD decimal.Decimal, original *BaseUSDCWithdrawalQuote) (BaseUSDCWithdrawalQuote, error) {
	var empty BaseUSDCWithdrawalQuote
	from, to, err := s.baseWithdrawalAddresses(ctx, user, sender, recipient, totalUSD)
	if err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	prices, err := s.depositPrices(ctx, baseusdc.AssetID, time.Now())
	if err != nil {
		return empty, err
	}
	if original != nil && (!original.USDPerUSDC.Equal(prices.pay) || !original.USDPerETH.Equal(prices.native) || original.RateSource != prices.source) {
		return empty, ErrBaseWithdrawalTermsChanged
	}
	node, err := s.currentBaseFeeBlock(ctx, s.quotes.assets[baseusdc.AssetID].network)
	if err != nil {
		return empty, err
	}
	q, err := node.quoteUSDCWithdrawal(from, to, totalUSD, prices, original)
	if err != nil || original == nil {
		return q, err
	}
	pending, err := s.PendingBaseNonce(ctx, from)
	if err != nil {
		return empty, err
	}
	if pending != q.Nonce {
		return empty, apperror.New(apperror.Conflict, fmt.Errorf("Base treasury has a pending transaction"))
	}
	return q, nil
}

func (n baseFeeSnapshot) usdcBalance(wallet string) (*big.Int, error) {
	return n.readWord(baseusdc.SepoliaContract, "0x"+balanceOfSelector+strings.Repeat("0", 24)+wallet[2:])
}

func (n baseFeeSnapshot) quoteUSDCWithdrawal(from, to string, total decimal.Decimal, prices depositPrices, original *BaseUSDCWithdrawalQuote) (BaseUSDCWithdrawalQuote, error) {
	var empty BaseUSDCWithdrawalQuote
	inventory, err := n.usdcBalance(from)
	if err != nil {
		return empty, err
	}
	unavailable := apperror.New(apperror.ServiceUnavailable, fmt.Errorf("insufficient Base treasury USDC for withdrawal"))
	if inventory.Sign() == 0 {
		return empty, unavailable
	}
	tx, next, err := n.withdrawalEnvelope(from, baseusdc.SepoliaContract)
	if err != nil {
		return empty, err
	}
	target := common.HexToAddress(to)
	tx.Value = new(big.Int)
	probe := big.NewInt(1)
	if original != nil {
		probe = original.NetAtoms.BigInt()
		if probe.Sign() <= 0 || probe.Cmp(inventory) > 0 {
			return empty, unavailable
		}
	}
	tx.Data = baseusdc.TransferData(target, probe)
	gas, err := n.estimateWithdrawalGas(from, tx)
	if err != nil {
		return empty, err
	}
	// The number of nonzero calldata bytes can change with the final token amount.
	// Only raise the gas limit; stop if exact calldata does not fit a stable budget.
	const maxGasEstimates = 4
	for range maxGasEstimates {
		tx.Gas = gas
		units := new(big.Int).SetUint64(gas)
		l1Cap, err := n.withdrawalL1Budget(tx)
		if err != nil {
			return empty, err
		}
		operator, err := n.readWord(BaseGasPriceOracle, baseOracleCall("getOperatorFee(uint256)", units))
		if err != nil {
			return empty, err
		}
		if original != nil {
			if err := limitBaseWithdrawalFee(tx, next, l1Cap, operator, original.FeeBudgetWei); err != nil {
				return empty, err
			}
		}
		feeCap := new(big.Int).Mul(units, tx.GasFeeCap)
		feeCap.Add(feeCap, l1Cap).Add(feeCap, operator)
		var net decimal.Decimal
		if original != nil {
			net = original.NetAtoms
		} else {
			remaining := total.Sub(decimal.NewFromBigInt(feeCap, -18).Mul(prices.native))
			net, _ = remaining.Shift(6).QuoRem(prices.pay, 0)
		}
		if !net.IsPositive() {
			return empty, apperror.New(apperror.WithdrawalBudgetTooLow, fmt.Errorf("network fee budget exhausts USDC withdrawal"))
		}
		if net.BigInt().Cmp(inventory) > 0 {
			return empty, unavailable
		}
		tx.Data = baseusdc.TransferData(target, net.BigInt())
		tx.Gas = 0
		exact, err := n.estimateWithdrawalGas(from, tx)
		if err != nil {
			return empty, err
		}
		if exact > gas {
			gas = exact
			continue
		}
		tx.Gas = gas
		if err := n.checkWithdrawalWallets(from, to, feeCap); err != nil {
			if original != nil && errors.Is(err, errBaseWithdrawalRecipientCode) {
				return empty, ErrBaseWithdrawalTermsChanged
			}
			return empty, err
		}
		var success common.Hash
		if err := n.rpc("eth_call", []any{withdrawalCall(from, tx), n.tag}, &success); err != nil {
			return empty, err
		}
		if success.Big().Cmp(big.NewInt(1)) != 0 {
			return empty, apperror.New(apperror.Unprocessable, fmt.Errorf("USDC transfer simulation did not return true"))
		}
		l1, err := n.withdrawalL1Estimate(tx)
		if err != nil {
			return empty, err
		}
		if l1.Cmp(l1Cap) > 0 {
			return empty, apperror.New(apperror.Conflict, fmt.Errorf("L1 estimate exceeds USDC withdrawal budget"))
		}
		operatorEstimate := operator
		if gas != exact {
			operatorEstimate, err = n.readWord(BaseGasPriceOracle, baseOracleCall("getOperatorFee(uint256)", new(big.Int).SetUint64(exact)))
			if err != nil {
				return empty, err
			}
		}
		l2 := new(big.Int).Mul(new(big.Int).SetUint64(exact), new(big.Int).Add(next, tx.GasTipCap))
		estimate := new(big.Int).Add(l2, l1)
		estimate.Add(estimate, operatorEstimate)
		if estimate.Cmp(feeCap) > 0 {
			return empty, apperror.New(apperror.Conflict, fmt.Errorf("estimated USDC network cost exceeds budget"))
		}
		premium, err := n.usdcFirstReceiptFee(from, to, tx, exact, new(big.Int).Add(next, tx.GasTipCap), operatorEstimate)
		if err != nil {
			return empty, err
		}
		if original != nil && premium.IsPositive() && !original.FirstReceiptFeeWei.IsPositive() {
			return empty, ErrBaseWithdrawalTermsChanged
		}
		until := n.block.expiresAt()
		if prices.until.Before(until) {
			until = prices.until
		}
		if !until.After(time.Now()) {
			return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("expired Base USDC quote"))
		}
		wei := func(v *big.Int) decimal.Decimal { return decimal.NewFromBigInt(v, 0) }
		return BaseUSDCWithdrawalQuote{
			FirstReceiptFeeWei: premium, Sender: from, Recipient: to, TotalUSD: total, USDPerUSDC: prices.pay, USDPerETH: prices.native,
			Nonce: tx.Nonce, MaxFeePerGas: wei(tx.GasFeeCap), PriorityFeePerGas: wei(tx.GasTipCap), NetAtoms: net, FeeBudgetWei: wei(feeCap), EstimatedFeeWei: wei(estimate), L2EstimateWei: wei(l2), L1EstimateWei: wei(l1),
			L1BudgetWei: wei(l1Cap), OperatorWei: wei(operatorEstimate), GasLimit: gas, BlockHash: n.block.Hash.Hex(),
			BlockNumber: uint64(n.block.Number), RateSource: prices.source, RateVersion: prices.version, ExpiresAt: until.UTC(),
		}, nil
	}
	return empty, apperror.New(apperror.Conflict, fmt.Errorf("USDC gas estimate changed repeatedly"))
}

// Simulate the identical calldata and block with one unit already in the
// recipient's USDC balance. Check the proxy's balanceOf view under the override
// before using the gas difference. Neither simulation changes chain state.
func (n baseFeeSnapshot) usdcFirstReceiptFee(from, to string, tx *types.DynamicFeeTx, actual uint64, price, operator *big.Int) (decimal.Decimal, error) {
	balance, err := n.usdcBalance(to)
	if err != nil || balance.Sign() != 0 {
		return decimal.Zero, err
	}
	standard, err := n.usdcGasAtBalance(from, to, tx, common.BigToHash(big.NewInt(1)))
	if err != nil {
		return decimal.Zero, err
	}
	if standard >= actual {
		return decimal.Zero, nil
	}
	ordinaryOperator, err := n.readWord(BaseGasPriceOracle, baseOracleCall("getOperatorFee(uint256)", new(big.Int).SetUint64(standard)))
	if err != nil {
		return decimal.Zero, err
	}
	delta := new(big.Int).Mul(new(big.Int).SetUint64(actual-standard), price)
	delta.Add(delta, operator).Sub(delta, ordinaryOperator)
	return decimal.Max(decimal.Zero, decimal.NewFromBigInt(delta, 0)), nil
}

// Verify the effective USDC balance before using an alternate state for gas
// estimation. An RPC that ignores the override must not set a fee budget.
func (n baseFeeSnapshot) usdcGasAtBalance(from, to string, tx *types.DynamicFeeTx, unit common.Hash) (uint64, error) {
	const sepoliaUSDCBalanceSlot = 9
	addrWord := common.HexToHash(to)
	slotWord := common.BigToHash(big.NewInt(sepoliaUSDCBalanceSlot))
	key := crypto.Keccak256Hash(addrWord[:], slotWord[:])
	override := map[string]any{baseusdc.SepoliaContract: map[string]any{"stateDiff": map[string]common.Hash{key.Hex(): unit}}}
	read := map[string]string{"to": baseusdc.SepoliaContract, "data": "0x" + balanceOfSelector + addrWord.Hex()[2:]}
	var observed common.Hash
	if err := n.rpc("eth_call", []any{read, n.tag, override}, &observed); err != nil {
		return 0, err
	}
	if observed != unit {
		return 0, invalid("Base USDC comparison balance does not match the simulated storage slot")
	}
	control := *tx
	control.Gas = 0
	var gas hexutil.Uint64
	if err := n.rpc("eth_estimateGas", []any{withdrawalCall(from, &control), n.tag, override}, &gas); err != nil {
		return 0, err
	}
	if uint64(gas) < params.TxGas {
		return 0, invalid("incomplete Base USDC comparison gas")
	}
	return uint64(gas), nil
}
