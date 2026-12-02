package chainassets

import (
	"bytes"
	"context"
	"errors"
	"math/big"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseeth"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
)

func (s *Service) SupportsMerchantBase(asset string) bool {
	if s == nil {
		return false
	}
	r := s.quotes.base[asset]
	return r != nil && r.Recipient == r.FeePayer && s.quotes.baseExecutionWindow(asset) > 0
}

func (s *Service) PreviewMerchantBase(ctx context.Context, user int64, asset, order, usd, wallet string) (DepositPreview, error) {
	if order == "" || !s.SupportsMerchantBase(asset) {
		return DepositPreview{}, badTarget("merchant Base route unavailable")
	}
	return s.previewBasePayment(ctx, user, asset, usd, wallet, order)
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
	if atoms == nil || atoms.Sign() <= 0 || maxFee == nil || maxFee.Sign() <= 0 {
		return nil, time.Time{}, errors.New("positive refund and platform budget required")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	n, err := s.currentBaseFeeBlock(ctx, Network{ID: BaseSepolia, Family: Base, Testnet: true})
	if err != nil {
		return nil, time.Time{}, err
	}
	target := to
	if asset == baseusdc.AssetID {
		target = baseusdc.SepoliaContract
	} else if asset != BaseSepoliaETH {
		return nil, time.Time{}, errors.New("unsupported merchant change asset")
	}
	tx, next, err := n.withdrawalEnvelope(from, target)
	if err != nil {
		return nil, time.Time{}, err
	}
	tx.Value = atoms
	if asset == baseusdc.AssetID {
		tx.Value = new(big.Int)
		tx.Data = baseusdc.TransferData(common.HexToAddress(to), atoms)
	}
	gas, err := n.estimateWithdrawalGas(from, tx)
	if err != nil {
		return nil, time.Time{}, err
	}
	tx.Gas = gas + gas/10
	var result hexutil.Bytes
	if err = n.rpc("eth_call", []any{withdrawalCall(from, tx), n.tag}, &result); err != nil {
		return nil, time.Time{}, err
	}
	if (asset == baseusdc.AssetID && !bytes.Equal(result, common.LeftPadBytes([]byte{1}, 32))) || (asset == BaseSepoliaETH && len(result) != 0) {
		return nil, time.Time{}, errors.New("refund transfer simulation failed")
	}
	l1, err := n.withdrawalL1Budget(tx)
	if err != nil {
		return nil, time.Time{}, err
	}
	op, err := n.readWord(BaseGasPriceOracle, baseOracleCall("getOperatorFee(uint256)", new(big.Int).SetUint64(tx.Gas)))
	if err != nil {
		return nil, time.Time{}, err
	}
	if err = limitBaseWithdrawalFee(tx, next, l1, op, decimal.NewFromBigInt(maxFee, 0)); err != nil {
		return nil, time.Time{}, err
	}
	pending, err := s.PendingBaseNonce(ctx, from)
	if err != nil {
		return nil, time.Time{}, err
	}
	if pending != tx.Nonce {
		return nil, time.Time{}, errors.New("refund sender has pending transaction")
	}
	return tx, n.block.expiresAt(), nil
}

// A reverted receive call is conclusive only if the merchant authorization was
// still unused at that canonical block. Any unexpected use stays under review.
func (s *Service) MerchantBaseNonceUsed(ctx context.Context, q DepositPreview, blockHash string) (bool, error) {
	a, err := q.BaseAuthorization()
	if err != nil {
		return false, err
	}
	var tag any = "finalized"
	if blockHash != "" {
		tag = map[string]any{"blockHash": blockHash, "requireCanonical": true}
	}
	if proof, ok := a.BaseProof.(baseeth.Redemption); ok && q.MerchantOrderIdx != "" {
		to, data := proof.UsageCall()
		var words hexutil.Bytes
		if err := s.baseSepoliaRPC(ctx, "eth_call", []any{map[string]string{"to": to, "data": hexutil.Encode(data)}, tag}, &words); err != nil {
			return false, err
		}
		if len(words) != 5*32 {
			return false, errors.New("invalid Base ETH allowance state")
		}
		// Only an entirely unused storage record can release the order.
		return !bytes.Equal(words, make([]byte, 5*32)), nil
	}
	proof, ok := a.BaseProof.(baseusdc.Authorization)
	if !ok || !proof.Receive {
		return false, errors.New("merchant receive proof required")
	}
	data := append(crypto.Keccak256([]byte("authorizationState(address,bytes32)"))[:4], common.LeftPadBytes(a.From.Bytes(), 32)...)
	data = append(data, proof.Nonce.Bytes()...)
	var v common.Hash
	if err = s.baseSepoliaRPC(ctx, "eth_call", []any{map[string]string{"to": baseusdc.SepoliaContract, "data": hexutil.Encode(data)}, tag}, &v); err != nil {
		return false, err
	}
	if v.Big().BitLen() > 1 {
		return false, errors.New("invalid USDC authorization state")
	}
	return v.Big().Sign() != 0, nil
}
