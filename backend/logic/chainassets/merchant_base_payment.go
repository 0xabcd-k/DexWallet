package chainassets

import (
	"context"
	"errors"
	"math/big"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
)

func (s *Service) SupportsMerchantBaseUSDC() bool {
	if s == nil {
		return false
	}
	r := s.quotes.base[baseusdc.AssetID]
	return r != nil && r.Recipient == r.FeePayer && s.quotes.baseUSDCWindow > 0
}

func (s *Service) PreviewMerchantBaseUSDC(ctx context.Context, user int64, order, usd, wallet string) (DepositPreview, error) {
	if order == "" || !s.SupportsMerchantBaseUSDC() {
		return DepositPreview{}, badTarget("merchant Base USDC route unavailable")
	}
	return s.previewBasePayment(ctx, user, baseusdc.AssetID, usd, wallet, order)
}

type MerchantBaseTerms struct {
	Principal, FeeCap         decimal.Decimal
	ethRate, usdcRate, capETH decimal.Decimal
}

func merchantBaseTerms(q DepositPreview) (MerchantBaseTerms, error) {
	var m MerchantBaseTerms
	usd, e1 := decimal.NewFromString(q.TargetUSD)
	eth, e2 := decimal.NewFromString(q.GasUSDPerCoin)
	usdc, e3 := decimal.NewFromString(q.USDPerCoin)
	cap, e4 := q.BaseFeeLimitWei()
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || !usd.IsPositive() || !eth.IsPositive() || !usdc.IsPositive() {
		return m, errors.New("invalid merchant USD or Base fee terms")
	}
	m.ethRate, m.usdcRate, m.capETH = eth, usdc, decimal.NewFromBigInt(cap, -18)
	m.Principal, _ = merchantCoinAmounts(usd, decimal.Zero, usdc, 6)
	m.FeeCap, _ = merchantCoinAmounts(m.capETH.Mul(eth), decimal.Zero, usdc, 6)
	return m, nil
}

func (q DepositPreview) MerchantBasePayment() (MerchantBaseTerms, error) {
	m, err := merchantBaseTerms(q)
	if err != nil {
		return m, err
	}
	if q.AssetID != baseusdc.AssetID || q.MerchantOrderIdx == "" || q.Beneficiary != nil || q.FeePayer != q.Recipient || q.GasAssetID != BaseSepoliaETH || q.MaxGas != q.EstimatedGas || q.NetUSD != q.TargetUSD || m.Principal.Add(m.FeeCap).String() != q.PayQuantity || m.capETH.Mul(m.ethRate).String() != q.GasUSD {
		return m, errors.New("merchant Base payment differs from locked order")
	}
	return m, nil
}

// Settle with the original two rates. Separately rounded precollection can
// leave one atom of change even when the full ETH budget was used.
func (m MerchantBaseTerms) Settle(wei *big.Int) (fee, change, usd decimal.Decimal) {
	cost := decimal.Min(m.capETH, decimal.NewFromBigInt(wei, -18)).Mul(m.ethRate)
	fee, _ = cost.QuoRem(m.usdcRate, 6)
	return fee, m.FeeCap.Sub(fee), fee.Mul(m.usdcRate)
}

// Build the exact return transfer to the original wallet under a platform ETH budget.
func (s *Service) MerchantBaseChangeEnvelope(ctx context.Context, from, to string, atoms, maxFee *big.Int) (*types.DynamicFeeTx, time.Time, error) {
	if atoms == nil || atoms.Sign() <= 0 || maxFee == nil || maxFee.Sign() <= 0 {
		return nil, time.Time{}, errors.New("positive refund and platform budget required")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	n, err := s.currentBaseFeeBlock(ctx, Network{ID: BaseSepolia, Family: Base, Testnet: true})
	if err != nil {
		return nil, time.Time{}, err
	}
	tx, next, err := n.withdrawalEnvelope(from, baseusdc.SepoliaContract)
	if err != nil {
		return nil, time.Time{}, err
	}
	tx.Value = new(big.Int)
	tx.Data = baseusdc.TransferData(common.HexToAddress(to), atoms)
	gas, err := n.estimateWithdrawalGas(from, tx)
	if err != nil {
		return nil, time.Time{}, err
	}
	tx.Gas = gas + gas/10
	var ok common.Hash
	if err = n.rpc("eth_call", []any{withdrawalCall(from, tx), n.tag}, &ok); err != nil {
		return nil, time.Time{}, err
	}
	if ok.Big().Cmp(big.NewInt(1)) != 0 {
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
	proof, ok := a.BaseProof.(baseusdc.Authorization)
	if !ok || !proof.Receive {
		return false, errors.New("merchant receive proof required")
	}
	data := append(crypto.Keccak256([]byte("authorizationState(address,bytes32)"))[:4], common.LeftPadBytes(a.From.Bytes(), 32)...)
	data = append(data, proof.Nonce.Bytes()...)
	var v common.Hash
	var tag any = "finalized"
	if blockHash != "" {
		tag = map[string]any{"blockHash": blockHash, "requireCanonical": true}
	}
	if err = s.baseSepoliaRPC(ctx, "eth_call", []any{map[string]string{"to": baseusdc.SepoliaContract, "data": hexutil.Encode(data)}, tag}, &v); err != nil {
		return false, err
	}
	if v.Big().BitLen() > 1 {
		return false, errors.New("invalid USDC authorization state")
	}
	return v.Big().Sign() != 0, nil
}
