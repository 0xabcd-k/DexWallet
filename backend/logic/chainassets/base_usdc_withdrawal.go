package chainassets

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/ethereum/go-ethereum/common"
	"github.com/shopspring/decimal"
)

// BaseUSDCWithdrawalQuote uses token atoms for delivery and wei for all network costs.
type BaseUSDCWithdrawalQuote struct {
	Sender, Recipient                                      string
	TotalUSD, USDPerUSDC, USDPerETH                        decimal.Decimal
	NetAtoms, EstimatedFeeWei, FeeBudgetWei                decimal.Decimal
	L2EstimateWei, L1EstimateWei, L1BudgetWei, OperatorWei decimal.Decimal
	GasLimit                                               uint64
	BlockHash                                              string
	BlockNumber                                            uint64
	RateSource, RateVersion                                string
	ExpiresAt                                              time.Time
}

func (s *Service) QuoteBaseUSDCWithdrawal(ctx context.Context, user int64, sender, recipient string, totalUSD decimal.Decimal) (BaseUSDCWithdrawalQuote, error) {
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
	node, err := s.currentBaseFeeBlock(ctx, s.quotes.assets[baseusdc.AssetID].network)
	if err != nil {
		return empty, err
	}
	return node.quoteUSDCWithdrawal(from, to, totalUSD, prices)
}

func (n baseFeeSnapshot) usdcBalance(wallet string) (*big.Int, error) {
	return n.readWord(baseusdc.SepoliaContract, "0x"+balanceOfSelector+strings.Repeat("0", 24)+wallet[2:])
}

func (n baseFeeSnapshot) quoteUSDCWithdrawal(from, to string, total decimal.Decimal, prices depositPrices) (BaseUSDCWithdrawalQuote, error) {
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
	tx.Data = baseusdc.TransferData(target, big.NewInt(1))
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
		feeCap := new(big.Int).Mul(units, tx.GasFeeCap)
		feeCap.Add(feeCap, l1Cap).Add(feeCap, operator)
		remaining := total.Sub(decimal.NewFromBigInt(feeCap, -18).Mul(prices.native))
		net, _ := remaining.Shift(6).QuoRem(prices.pay, 0)
		if !net.IsPositive() {
			return empty, apperror.New(apperror.Unprocessable, fmt.Errorf("network fee budget exhausts USDC withdrawal"))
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
		until := n.block.expiresAt()
		if prices.until.Before(until) {
			until = prices.until
		}
		if !until.After(time.Now()) {
			return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("expired Base USDC quote"))
		}
		wei := func(v *big.Int) decimal.Decimal { return decimal.NewFromBigInt(v, 0) }
		return BaseUSDCWithdrawalQuote{
			Sender: from, Recipient: to, TotalUSD: total, USDPerUSDC: prices.pay, USDPerETH: prices.native,
			NetAtoms: net, FeeBudgetWei: wei(feeCap), EstimatedFeeWei: wei(estimate), L2EstimateWei: wei(l2), L1EstimateWei: wei(l1),
			L1BudgetWei: wei(l1Cap), OperatorWei: wei(operatorEstimate), GasLimit: gas, BlockHash: n.block.Hash.Hex(),
			BlockNumber: uint64(n.block.Number), RateSource: prices.source, RateVersion: prices.version, ExpiresAt: until.UTC(),
		}, nil
	}
	return empty, apperror.New(apperror.Conflict, fmt.Errorf("USDC gas estimate changed repeatedly"))
}
