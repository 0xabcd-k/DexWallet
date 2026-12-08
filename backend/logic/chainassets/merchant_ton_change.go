package chainassets

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/tonnative"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

type tonMerchantChange struct {
	budget, sent     decimal.Decimal
	network, reserve decimal.Decimal
}

// The return moves Jettons directly from the platform W5 to the original payer.
// Use the same accounts as the forward quote and bind its transfer query to that message.
func (s *Service) estimateTONMerchantJettonChange(ctx context.Context, n Network, ep Endpoint, platform, payer tonW5Account, token *tonDepositJetton, amount decimal.Decimal, query uint64, head time.Time) (tonMerchantChange, error) {
	var result tonMerchantChange
	if amount.IsZero() {
		return result, nil
	}
	if !token.receiverCanSend || !token.senderCanReceive || token.receiverBalance.LessThan(amount) {
		return result, fmt.Errorf("test USDT return unavailable for the quoted wallets or platform inventory")
	}
	atoms := amount.Shift(tonJettonDecimals).BigInt()
	payment, err := tonnative.JettonTransfer(token.receiver, payer.addr, platform.addr, atoms, big.NewInt(TONJettonTransferNano), big.NewInt(tonJettonForwardNano), query)
	if err != nil {
		return result, err
	}
	payload, err := tonW5Payload(platform.seqno, tonW5SignedExternal, uint32(head.Add(tonRelayValidity).Unix()), payment)
	if err != nil {
		return result, err
	}
	ext, err := tlb.ToCell(&tlb.ExternalMessage{DstAddr: platform.addr, Body: tonSignedBody(payload, make([]byte, ed25519.SignatureSize))})
	if err != nil {
		return result, err
	}
	trace, err := s.emulateTONDeposit(ctx, n, ep, tonDepositMessage{external: ext})
	if err != nil {
		return result, err
	}
	reverse := tonDepositJetton{sender: token.receiver, receiver: token.sender, receiverActive: true}
	costs, err := reverse.withdrawalCosts(trace, ext, payment.Body, platform.addr, payer.addr, "active", query, atoms, head)
	if err != nil {
		return result, err
	}
	if costs.dispatch.Add(decimal.New(TONJettonTransferNano, -9)).GreaterThan(platform.balance) {
		return result, fmt.Errorf("insufficient platform TON for test USDT change")
	}
	return tonMerchantChange{network: costs.network, reserve: costs.reserve}, nil
}

// The payment may return up to its entire network budget. Simulate this largest
// return to the original W5. At execution the exact change still needs a fresh
// simulation against the remaining grant; it can never be reduced to pay gas.
func (s *Service) estimateTONMerchantChange(ctx context.Context, n Network, ep Endpoint, platform, payer tonW5Account, change decimal.Decimal, head time.Time, storageAllowance decimal.Decimal) (tonMerchantChange, error) {
	var empty tonMerchantChange
	sent := change
	for range maxTONFeeSimulations {
		plan := TONMerchantReturn{Seqno: uint32(platform.seqno), ValidUntil: uint32(head.Add(tonRelayValidity).Unix()), SentNano: sent.Shift(9).IntPart()}
		fees, err := s.emulateMerchantReturn(ctx, n, ep, platform, payer.addr, plan, head)
		if err != nil {
			return empty, err
		}
		if sent.Add(fees.sender).GreaterThan(platform.balance) {
			return empty, fmt.Errorf("platform W5 balance insufficient for change")
		}
		next := change.Add(fees.recipient)
		if sent.Equal(next) {
			return tonMerchantChange{sent: sent, budget: fees.sender.Sub(fees.storage).Add(fees.recipient).Add(storageAllowance)}, nil
		}
		sent = next
	}
	return empty, fmt.Errorf("TON return does not preserve full change after recipient costs")
}

// TONMerchantReturn is the immutable external transfer, in nanoTON.
type TONMerchantReturn struct {
	Seqno, ValidUntil uint32
	SentNano          int64
}

func (p TONMerchantReturn) message(platform, payer *address.Address, signature []byte) (*cell.Cell, *cell.Cell, error) {
	if p.Seqno == 0 || p.ValidUntil == 0 || p.SentNano <= 0 || len(signature) != ed25519.SignatureSize {
		return nil, nil, errors.New("invalid TON return terms")
	}
	payload, err := tonW5Payload(uint64(p.Seqno), tonW5SignedExternal, p.ValidUntil, tonnative.Transfer(payer, big.NewInt(p.SentNano)))
	if err != nil {
		return nil, nil, err
	}
	external, err := tlb.ToCell(&tlb.ExternalMessage{DstAddr: platform, Body: tonSignedBody(payload, signature)})
	return payload, external, err
}

// PlatformStates binds a skipped return to this W5 and the consumed signed sequence.
func (p TONMerchantReturn) PlatformStates(q DepositPreview, blockTime int64) (code, before, after string, err error) {
	if q.TON == nil {
		return "", "", "", errors.New("missing merchant W5 terms")
	}
	w, err := tonQuotedWallet(q.FeePayer, q.TON.PlatformKey, p.Seqno)
	if err != nil {
		return "", "", "", err
	}
	return w5DispatchStates(w, p.ValidUntil, blockTime)
}

func (p TONMerchantReturn) Signed(q DepositPreview, key ed25519.PrivateKey, stored string) (sig, bodyHash string, wire []byte, err error) {
	if q.TON == nil || q.MerchantOrderIdx == "" || q.AssetID != TONTestnetNative {
		return "", "", nil, errors.New("expected native merchant TON order")
	}
	platform, err := tonQuotedWallet(q.FeePayer, q.TON.PlatformKey, p.Seqno)
	if err != nil {
		return "", "", nil, err
	}
	payer, err := tonQuotedWallet(q.WalletAddress, q.TON.UserKey, q.TON.UserSeqno)
	if err != nil {
		return "", "", nil, err
	}
	payload, _, err := p.message(platform.addr, payer.addr, make([]byte, 64))
	if err != nil {
		return "", "", nil, err
	}
	var signature []byte
	if stored != "" {
		signature, err = hex.DecodeString(stored)
	} else if len(key) == ed25519.PrivateKeySize {
		signature = ed25519.Sign(key, payload.Hash())
	}
	if err != nil || !ed25519.Verify(platform.key, payload.Hash(), signature) {
		return "", "", nil, errors.New("incorrect platform W5 change signature")
	}
	_, external, err := p.message(platform.addr, payer.addr, signature)
	if err != nil {
		return "", "", nil, err
	}
	return hex.EncodeToString(signature), hex.EncodeToString(tonSignedBody(payload, signature).Hash()), external.ToBOC(), nil
}

func (s *Service) emulateMerchantReturn(ctx context.Context, n Network, ep Endpoint, src tonW5Account, dst *address.Address, p TONMerchantReturn, head time.Time) (tonWithdrawalCosts, error) {
	_, external, err := p.message(src.addr, dst, make([]byte, 64))
	if err != nil {
		return tonWithdrawalCosts{}, err
	}
	trace, err := s.emulateTONDeposit(ctx, n, ep, tonDepositMessage{external: external})
	if err != nil {
		return tonWithdrawalCosts{}, err
	}
	return trace.withdrawalFees(external, src.addr, dst, "active", decimal.New(p.SentNano, -9), head)
}

// Recheck the actual change against the original grant. The extra recipient rent
// through expiry protects the net return. Any overdelivery stays with the payer.
func (s *Service) CheckMerchantReturn(ctx context.Context, q DepositPreview, due int64, c TONDepositFeeConfig, original *TONMerchantReturn) (TONMerchantReturn, error) {
	var p TONMerchantReturn
	cap, err := decimal.NewFromString(q.TONChangeBudget)
	if err != nil || !cap.IsPositive() || q.MerchantOrderIdx == "" || q.TON == nil || q.AssetID != TONTestnetNative || due <= 0 || decimal.New(due, -9).GreaterThan(decimal.RequireFromString(q.MaxGas)) {
		return p, errors.New("invalid TON merchant change authorization")
	}
	n, _, err := s.tonTestnet()
	if err != nil {
		return p, err
	}
	route, err := newTONDepositRoute(c, n)
	if err != nil {
		return p, err
	}
	if route.platform != q.FeePayer {
		return p, errors.New("merchant return platform changed")
	}
	at, err := s.tonDepositHead(ctx, n, route.emulator, time.Now)
	if err != nil {
		return p, err
	}
	src, err := s.tonDepositWallet(ctx, n, route.emulator, q.FeePayer)
	if err != nil {
		return p, err
	}
	dest, err := tonQuotedWallet(q.WalletAddress, q.TON.UserKey, q.TON.UserSeqno)
	if err != nil {
		return p, err
	}
	dst, err := s.tonDepositWallet(ctx, n, route.emulator, dest.addr.StringRaw())
	if err != nil {
		return p, err
	}
	if src.seqno >= math.MaxUint32 {
		return p, errors.New("W5 sequence outside supported range")
	}
	amount := decimal.New(due, -9)
	if original == nil {
		rent, err := s.tonStorageAllowance(ctx, n, route.emulator, dst, at, nil)
		if err != nil {
			return p, err
		}
		quote, err := s.estimateTONMerchantChange(ctx, n, route.emulator, src, dst, amount.Add(rent.w5), at, decimal.Zero)
		if err != nil {
			return p, err
		}
		if quote.budget.Add(rent.w5).GreaterThan(cap) {
			return p, errors.New("change cost exceeds authorized TON budget")
		}
		return TONMerchantReturn{uint32(src.seqno), uint32(at.Add(tonRelayValidity).Unix()), quote.sent.Shift(9).IntPart()}, nil
	}
	p = *original
	if src.seqno != uint64(p.Seqno) || time.Now().Unix() >= int64(p.ValidUntil) {
		return p, errors.New("original return sequence or deadline unavailable")
	}
	fees, err := s.emulateMerchantReturn(ctx, n, route.emulator, src, dst.addr, p, at)
	if err != nil {
		return p, err
	}
	sent := decimal.New(p.SentNano, -9)
	if sent.Sub(fees.recipient).LessThan(amount) || sent.Sub(amount).Add(fees.sender).Sub(fees.storage).GreaterThan(cap) || src.balance.LessThan(sent.Add(fees.sender)) {
		return p, errors.New("original return cannot deliver the full change within budget")
	}
	return p, nil
}
