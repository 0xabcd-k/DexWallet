package backoffice

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/shopspring/decimal"
)

type TONShortfallChain interface {
	PriceTONShortfall(context.Context, int64, string, string, string, string, string, int64) (chainassets.TONShortfallPrice, error)
	AdmitTONDeposit(context.Context, int64, chainassets.DepositPreview, string) error
}

func (s *Service) ReviewTONShortfall(ctx context.Context, actor Actor, in ReceiptMatch, previous, signature, fault string) error {
	return s.reviewShortfall(ctx, actor, in, previous, signature, fault, chainassets.TONTestnet)
}

func (s *Service) ListTONShortfalls(ctx context.Context, actor user.Actor, a ShortfallAccess, page int64) ([]Shortfall, bool, error) {
	a.network = chainassets.TONTestnet
	return s.listShortfalls(ctx, actor, a, page)
}

// All amounts here are in nanoton. A wallet contribution is part of the
// network cost, never a second charge. Storage of platform accounts is exempt.
func (v Shortfall) tonFee(total, storage, paid int64) (decimal.Decimal, error) {
	p := v.TON
	if p == nil || total <= 0 || storage < 0 || storage > total || paid < 0 || paid > total-storage || p.GasNano <= 0 || p.WalletPaidNano < 0 || p.WalletPaidNano > p.GasNano {
		return decimal.Zero, chainreceipt.ErrReceiveMismatch
	}
	rate, e := decimal.NewFromString(p.TONUSD)
	if e != nil || !rate.IsPositive() {
		return decimal.Zero, chainreceipt.ErrReceiveMismatch
	}
	switch v.Responsibility {
	case SurplusPlatform:
		return decimal.Zero, nil
	case SurplusPayer:
		nano := min(total-storage-paid, p.GasNano-max(paid, p.WalletPaidNano))
		return decimal.New(max(nano, 0), -9).Mul(rate).Truncate(2), nil
	}
	return decimal.Zero, chainreceipt.ErrReceiveMismatch
}

func (v Shortfall) tonAmounts() (decimal.Decimal, decimal.Decimal, error) {
	p := v.TON
	gap, e := chainreceipt.MerchantShortfall(&model.ChainReceiveRequest{Purpose: chainreceipt.ReceiveMerchantPayment, AmountAtoms: v.TotalAtoms}, v.FirstAtoms)
	if e != nil || gap != v.DueAtoms || p == nil || p.ValidUntil != v.ValidUntil || v.FirstInstruction != 0 || !chainassets.IsTONWithdrawalAsset(v.AssetID) {
		return decimal.Zero, decimal.Zero, chainreceipt.ErrReceiveMismatch
	}
	rate, e := decimal.NewFromString(p.AssetUSD)
	if e != nil || !rate.IsPositive() || v.AssetID == chainassets.TONTestnetNative && p.AssetUSD != p.TONUSD {
		return decimal.Zero, decimal.Zero, chainreceipt.ErrReceiveMismatch
	}
	scale := int32(9)
	if v.AssetID == chainassets.TONDepositTestUSDT {
		scale = 6
	}
	fee, e := v.tonFee(p.GasNano, 0, p.WalletPaidNano)
	return decimal.RequireFromString(gap).Shift(-scale).Mul(rate), fee, e
}

// The W5 signature authorizes only the on-chain action. Independently bind
// that action and the emulated platform dispatch to the exact USD consent.
func (v Shortfall) TONConsent() (chainassets.DepositPreview, [32]byte, error) {
	var zero [32]byte
	_, fee, e := v.tonAmounts()
	if e != nil || fee.StringFixed(2) != v.FeeUSD {
		return chainassets.DepositPreview{}, zero, chainreceipt.ErrReceiveMismatch
	}
	p := v.TON
	q, e := p.Preview(v.AssetID, v.Wallet, v.Collector, v.DueAtoms, v.Memo, v.ExpiresAt)
	if e != nil {
		return q, zero, e
	}
	t := p.Terms
	n := func(i int64) string { return strconv.FormatInt(i, 10) }
	parts := []string{"DexWallet TON shortfall v1", "ton-testnet", "-3", v.AssetID, v.AccountIdx, v.AttemptIdx, v.RequestIdx, v.MerchantIdx,
		v.Wallet, v.Collector, v.Memo, v.FirstSignature, v.FirstAtoms, v.TotalAtoms, v.DueAtoms, v.Responsibility, v.PriorUSD,
		n(p.GasNano), n(p.WalletPaidNano), v.FeeUSD, p.TONUSD, p.AssetUSD, n(p.RelayNano), n(p.SurplusNano),
		t.UserKey, t.PlatformKey, n(int64(t.UserSeqno)), n(int64(t.PlatformSeqno)), t.AuthorizationHash, p.EmulatedHash,
		n(v.ExpiresAt), n(p.QuotedAt), n(p.ValidUntil), n(int64(t.ValidUntil))}
	return q, sha256.Sum256([]byte(strings.Join(parts, "\n"))), nil
}

func (v Shortfall) tonCall(sig, order string) (chainassets.DepositPreview, chainassets.TONDepositRelay, error) {
	q, d, e := v.TONConsent()
	var empty chainassets.TONDepositRelay
	if e != nil {
		return q, empty, e
	}
	proof, e1 := hex.DecodeString(order)
	pub, e2 := hex.DecodeString(q.TON.UserKey)
	wallet, e3 := hex.DecodeString(sig)
	if v.Responsibility == SurplusPlatform && v.TON.WalletPaidNano > 0 || e1 != nil || e2 != nil || e3 != nil || len(wallet) != ed25519.SignatureSize || len(pub) != ed25519.PublicKeySize || v.Digest != hex.EncodeToString(d[:]) || !ed25519.Verify(pub, d[:], proof) {
		return q, empty, apperror.New(apperror.PermissionDenied, nil)
	}
	r, e := q.TONRelay(wallet, nil)
	if e != nil {
		return q, empty, apperror.New(apperror.PermissionDenied, e)
	}
	return q, r, nil
}

func (s *Service) QuoteTONShortfall(ctx context.Context, chain TONShortfallChain, actor user.Actor, a ShortfallAccess, attempt string) (Shortfall, error) {
	a.network = chainassets.TONTestnet
	return s.quoteShortfall(ctx, actor, a, attempt, func(v *Shortfall) error {
		price, e := chain.PriceTONShortfall(ctx, actor.UserID, v.AssetID, v.Wallet, v.Collector, v.DueAtoms, v.Memo, v.ExpiresAt)
		if e != nil {
			return e
		}
		if price.Terms.UserKey != a.PublicKey {
			return chainreceipt.ErrReceiveMismatch
		}
		v.TON, v.ValidUntil = &price, price.ValidUntil
		// A Jetton wallet can spend its own reserve. A zero USD hold would
		// not prevent the payer being charged on a platform-caused attempt.
		if v.Responsibility == SurplusPlatform && price.WalletPaidNano > 0 {
			v.ExecutionEnabled = false
		}
		_, fee, e := v.tonAmounts()
		if e != nil {
			return e
		}
		v.FeeUSD = fee.StringFixed(2)
		q, d, e := v.TONConsent()
		if e != nil {
			return e
		}
		if _, e = q.TONRelay(nil, nil); e != nil {
			return e
		}
		v.Digest = hex.EncodeToString(d[:])
		return nil
	})
}

func (s *Service) AuthorizeTONShortfall(ctx context.Context, chain TONShortfallChain, actor user.Actor, attempt, sig, order string) (Shortfall, error) {
	if chain == nil {
		return Shortfall{}, apperror.New(apperror.ServiceUnavailable, nil)
	}
	return s.authorizeShortfall(ctx, shortfallAdmission{ton: chain, orderSig: order}, actor, attempt, sig)
}
