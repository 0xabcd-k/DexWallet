package chainassets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/shopspring/decimal"
)

// The chain signature is public and covers no off-chain beneficiary. Bind it
// separately to the authenticated user's immutable quote without a paid memo.
func NileDepositOrderDigest(idx, txID string) [32]byte {
	return sha256.Sum256([]byte("DexWallet/1/tron-nile/trx/self-deposit/" + idx + "/" + txID))
}

func (q DepositPreview) NileDepositOrderDigest() [32]byte {
	if q.Beneficiary != nil {
		return sha256.Sum256([]byte("DexWallet/1/tron-nile/trx/beneficiary-deposit/" + q.QuoteIdx + "/" + q.Beneficiary.Idx + "/" + q.MessageSHA256))
	}
	if q.AssetID == TRONNileTRX {
		return NileDepositOrderDigest(q.QuoteIdx, q.MessageSHA256)
	}
	return sha256.Sum256([]byte("DexWallet/1/" + q.AssetID + "/self-deposit/" + q.QuoteIdx + "/" + q.MessageSHA256))
}

func (q DepositPreview) NileDepositTransfer() (tronnative.Transfer, error) {
	var t tronnative.Transfer
	if b := q.Beneficiary; b != nil && (q.AssetID != TRONNileTRX || b.UserID <= 0 || b.Idx == "") {
		return t, errors.New("invalid Nile deposit beneficiary")
	}
	if q.PayDecimals != 6 || q.GasDecimals != 6 || q.GasAssetID != TRONNileTRX || !q.WalletFeePreview || q.TRONReference == nil || q.EstimatedGas != "0" || q.MaxGas != "0" || !rateSyntax.MatchString(q.PayQuantity) {
		return t, errors.New("signed Nile wallet quote required")
	}
	if _, err := tronnative.AddressBytes(q.FeePayer); err != nil || q.FeePayer == q.WalletAddress {
		return t, errors.New("invalid Nile resource owner")
	}
	amount, _ := decimal.NewFromString(q.PayQuantity)
	atoms := amount.Shift(6)
	if !atoms.IsInteger() || !atoms.IsPositive() {
		return t, errors.New("invalid Nile deposit precision or amount")
	}
	t = tronnative.Transfer{Reference: *q.TRONReference, Expiration: q.TRONReference.Timestamp + tronnative.Lifetime.Milliseconds(), Sender: q.WalletAddress, Recipient: q.Recipient}
	switch q.AssetID {
	case TRONNileTRX:
		if !atoms.BigInt().IsInt64() || q.DelegatedEnergy != 0 {
			return t, errors.New("invalid TRX amount or Energy")
		}
		t.Sun = atoms.IntPart()
	case nileDepositUSDTID:
		if q.DelegatedEnergy <= 0 {
			return t, errors.New("missing delegated Energy for USDT")
		}
		t.TokenContract, t.TokenAtoms, t.FeeLimitSun = NileDepositUSDTContract, atoms.BigInt().String(), nileUSDTFeeLimitSun
	default:
		return t, errors.New("unsupported Nile deposit asset")
	}
	raw, err := t.Raw()
	if err != nil || tronnative.TxID(raw) != q.MessageSHA256 || tronnative.SingleSignatureBandwidth(raw) != q.DelegatedBandwidth || t.Expiration <= q.ExpiresAt {
		return t, errors.New("Nile deposit differs from confirmed transfer or bandwidth")
	}
	return t, nil
}

func (q DepositPreview) BindNileDeposit(userSig, orderSig string) (tronnative.Signed, error) {
	t, err := q.NileDepositTransfer()
	if err != nil {
		return tronnative.Signed{}, err
	}
	if _, err = tronnative.VerifyOwner(t.Sender, q.NileDepositOrderDigest(), orderSig); err != nil {
		return tronnative.Signed{}, err
	}
	raw, _ := t.Raw()
	return t.Bind(hex.EncodeToString(raw), q.MessageSHA256, userSig)
}

func (s *Service) AdmitNileDeposit(ctx context.Context, user int64, q DepositPreview) error {
	r := s.quotes.tron[q.AssetID]
	if (q.Beneficiary != nil && !s.SupportsBeneficiaryDeposit(q.AssetID)) || !s.quotes.tronExecution[q.AssetID] || r == nil || r.resourceOwner != q.FeePayer || r.recipient != q.Recipient {
		return apperror.New(apperror.Unprocessable, errors.New("Nile deposit route disabled or changed"))
	}
	if s.limiter == nil {
		return apperror.New(apperror.ServiceUnavailable, errors.New("missing Nile limiter"))
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return err
	}
	return s.CheckNileDepositResources(ctx, q)
}

// Recheck the original payer, single owner, active recipient and full platform
// delegation immediately before broadcasting the exact previously signed wire.
func (s *Service) CheckNileDepositResources(ctx context.Context, q DepositPreview) error {
	t, err := q.NileDepositTransfer()
	if err != nil {
		return err
	}
	route, err := newNileDepositRoute(TRONDepositFeeConfig{ResourceOwner: q.FeePayer, Recipient: q.Recipient})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	n, e, err := s.nileFull(ctx)
	if err != nil {
		return err
	}
	head, err := s.nileDepositHead(ctx, n, e)
	if err != nil {
		return err
	}
	if head.Height < t.Reference.Height || head.Timestamp < t.Reference.Timestamp || (head.Height == t.Reference.Height && head.ID != t.Reference.ID) {
		return apperror.New(apperror.ServiceUnavailable, errors.New("Nile resource node behind or inconsistent with original reference"))
	}
	if t.TokenContract != "" && t.TokenContract != s.NileUSDTContract() {
		return errors.New("configured Nile deposit token changed")
	}
	wallet, _ := tronnative.AddressBytes(t.Sender)
	energy, err := estimateNileResources(s.nileQuoteReader(ctx, n, e), hex.EncodeToString(wallet), route, t, q.DelegatedBandwidth)
	if err == nil && energy > q.DelegatedEnergy {
		return apperror.New(apperror.ServiceUnavailable, errors.New("current Energy exceeds confirmed budget"))
	}
	return err
}
