package backoffice

import (
	"context"
	"math/big"
	"strconv"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
)

type BaseShortfallChain interface {
	PriceBaseShortfall(context.Context, int64, string, string, string, string, int64) (chainassets.BaseShortfallPrice, error)
	AdmitBaseDeposit(context.Context, int64, chainassets.DepositPreview, []byte) error
}

func (v Shortfall) baseFee(wei string) (decimal.Decimal, error) {
	actual, ok := new(big.Int).SetString(wei, 10)
	cap, valid := new(big.Int).SetString(v.FeeCapWei, 10)
	price, e := decimal.NewFromString(v.ETHUSD)
	if !ok || actual.BitLen() > 256 || actual.Sign() < 0 || !valid || cap.Sign() <= 0 || cap.BitLen() > 256 || e != nil || !price.IsPositive() {
		return decimal.Zero, chainreceipt.ErrReceiveMismatch
	}
	if v.Responsibility == SurplusPlatform {
		return decimal.Zero, nil
	}
	if v.Responsibility != SurplusPayer {
		return decimal.Zero, chainreceipt.ErrReceiveMismatch
	}
	if actual.Cmp(cap) > 0 {
		actual = cap
	}
	return decimal.NewFromBigInt(actual, -18).Mul(price).Truncate(2), nil
}

func (v Shortfall) baseAmounts() (decimal.Decimal, decimal.Decimal, error) {
	gap, err := chainreceipt.MerchantShortfall(&model.ChainReceiveRequest{Purpose: chainreceipt.ReceiveMerchantPayment, AmountAtoms: v.TotalAtoms}, v.FirstAtoms)
	amount, e := decimal.NewFromString(v.DueAtoms)
	price, p := decimal.NewFromString(v.AssetUSD)
	if !chainassets.IsBaseWithdrawalAsset(v.AssetID) || err != nil || gap != v.DueAtoms || e != nil || p != nil || !price.IsPositive() || v.FirstInstruction < 0 || v.ValidBefore > v.ExpiresAt {
		return decimal.Zero, decimal.Zero, chainreceipt.ErrReceiveMismatch
	}
	places := int32(6)
	if v.AssetID == chainassets.BaseSepoliaETH {
		if v.AssetUSD != v.ETHUSD || v.FirstInstruction != 0 {
			return decimal.Zero, decimal.Zero, chainreceipt.ErrReceiveMismatch
		}
		places = 18
	}
	fee, err := v.baseFee(v.FeeCapWei)
	return amount.Shift(-places).Mul(price), fee, err
}

// Commit to the entire consent in the EIP-3009 nonce or the delegation salt.
// No reusable transfer authorization is issued to another relayer.
func (v Shortfall) BasePreview() (chainassets.DepositPreview, error) {
	_, usd, err := v.baseAmounts()
	if err != nil || usd.StringFixed(2) != v.FeeUSD {
		return chainassets.DepositPreview{}, chainreceipt.ErrReceiveMismatch
	}
	n := func(i int64) string { return strconv.FormatInt(i, 10) }
	terms := []string{"DexWallet Base shortfall v1", n(chainassets.BaseSepoliaChainID), v.AssetID,
		v.AccountIdx, v.AttemptIdx, v.RequestIdx, v.MerchantIdx, v.Wallet, v.Collector,
		v.FirstSignature, n(v.FirstInstruction), v.FirstAtoms, v.TotalAtoms, v.DueAtoms,
		v.Responsibility, v.PriorUSD, v.FeeCapWei, v.FeeUSD, v.ETHUSD, v.AssetUSD,
		n(v.ExpiresAt), n(v.QuotedAt), n(v.ValidUntil), n(v.ValidBefore),
	}
	nonce := crypto.Keccak256Hash([]byte(strings.Join(terms, "\n")))
	return chainassets.BaseShortfallPreview(v.AssetID, v.Wallet, v.Collector, v.AttemptIdx, v.DueAtoms, nonce, chainassets.BaseShortfallPrice{
		FeeCapWei: v.FeeCapWei, QuotedAt: v.QuotedAt, ValidUntil: v.ValidUntil, ValidBefore: v.ValidBefore,
	})
}

func (v Shortfall) baseCall(signature string) (chainassets.DepositPreview, []byte, error) {
	q, err := v.BasePreview()
	if err != nil {
		return q, nil, err
	}
	a, err := q.BaseAuthorization()
	if err != nil || v.Digest != a.Digest().Hex() {
		return q, nil, chainreceipt.ErrReceiveMismatch
	}
	data, err := a.Data(signature)
	if err != nil {
		return q, nil, apperror.New(apperror.PermissionDenied, err)
	}
	return q, data, nil
}

func (s *Service) QuoteBaseShortfall(ctx context.Context, chain BaseShortfallChain, actor user.Actor, a ShortfallAccess, attempt string) (Shortfall, error) {
	a.network = chainassets.BaseSepolia
	return s.quoteShortfall(ctx, actor, a, attempt, func(v *Shortfall) error {
		p, e := chain.PriceBaseShortfall(ctx, actor.UserID, v.AssetID, v.Wallet, v.Collector, v.DueAtoms, v.ExpiresAt)
		if e != nil {
			return e
		}
		v.FeeCapWei, v.ETHUSD, v.AssetUSD, v.QuotedAt, v.ValidUntil, v.ValidBefore = p.FeeCapWei, p.ETHUSD, p.AssetUSD, p.QuotedAt, p.ValidUntil, p.ValidBefore
		_, usd, e := v.baseAmounts()
		if e != nil {
			return e
		}
		v.FeeUSD = usd.StringFixed(2)
		q, e := v.BasePreview()
		if e != nil {
			return e
		}
		auth, e := q.BaseAuthorization()
		if e != nil {
			return e
		}
		v.Digest = auth.Digest().Hex()
		return nil
	})
}
func (s *Service) AuthorizeBaseShortfall(ctx context.Context, chain BaseShortfallChain, actor user.Actor, attempt, sig string) (Shortfall, error) {
	if chain == nil {
		return Shortfall{}, apperror.New(apperror.ServiceUnavailable, nil)
	}
	return s.authorizeShortfall(ctx, shortfallAdmission{base: chain}, actor, attempt, sig)
}
