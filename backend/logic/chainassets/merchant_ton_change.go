package chainassets

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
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
	plan := TONMerchantReturn{Seqno: uint32(platform.seqno), ValidUntil: uint32(head.Add(tonRelayValidity).Unix())}
	reverse := tonDepositJetton{sender: token.receiver, receiver: token.sender, receiverActive: true}
	return s.emulateMerchantJettonReturn(ctx, n, ep, platform, payer, "active", reverse, plan, query, atoms, head)
}

func (s *Service) emulateMerchantJettonReturn(ctx context.Context, n Network, ep Endpoint, platform, payer tonW5Account, ownerState string, token tonDepositJetton, p TONMerchantReturn, query uint64, atoms *big.Int, head time.Time) (tonMerchantChange, error) {
	var result tonMerchantChange
	payment, err := merchantJettonTransfer(token.sender, payer.addr, platform.addr, atoms, query)
	if err != nil {
		return result, err
	}
	_, ext, err := p.external(platform.addr, payment, make([]byte, ed25519.SignatureSize))
	if err != nil {
		return result, err
	}
	trace, err := s.emulateTONDeposit(ctx, n, ep, tonDepositMessage{external: ext})
	if err != nil {
		return result, err
	}
	costs, err := token.withdrawalCosts(trace, ext, payment.Body, platform.addr, payer.addr, ownerState, query, atoms, head)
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
		nano := sent.Shift(9)
		if !nano.IsInteger() || !nano.BigInt().IsInt64() {
			return empty, errors.New("TON return amount outside supported range")
		}
		plan := TONMerchantReturn{Seqno: uint32(platform.seqno), ValidUntil: uint32(head.Add(tonRelayValidity).Unix()), SentNano: nano.IntPart()}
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

// SentNano is the native payment or the TON attached to a Jetton transfer.
type TONMerchantReturn struct {
	FullUSDTRefund        bool `json:",omitempty"`
	Seqno, ValidUntil     uint32
	SentNano, JettonAtoms int64
}

func (p TONMerchantReturn) message(platform, payer *address.Address, signature []byte) (*cell.Cell, *cell.Cell, error) {
	if p.SentNano <= 0 || p.JettonAtoms != 0 {
		return nil, nil, errors.New("invalid native return amount")
	}
	return p.external(platform, tonnative.Transfer(payer, big.NewInt(p.SentNano)), signature)
}

func (p TONMerchantReturn) external(platform *address.Address, payment *tlb.InternalMessage, signature []byte) (*cell.Cell, *cell.Cell, error) {
	if p.Seqno == 0 || p.ValidUntil == 0 || len(signature) != ed25519.SignatureSize {
		return nil, nil, errors.New("invalid TON return terms")
	}
	payload, err := tonW5Payload(uint64(p.Seqno), tonW5SignedExternal, p.ValidUntil, payment)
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

// Keep a merchandise refund distinct from the same order's change, including
// when both transfers happen to move the same number of Jettons.
func (p TONMerchantReturn) JettonQuery(q DepositPreview) (uint64, error) {
	query, err := q.MerchantReturnQuery()
	if err != nil || !p.FullUSDTRefund {
		return query, err
	}
	principal, err := q.MerchantTONUSDTPrincipal()
	if err != nil || !decimal.New(p.JettonAtoms, -tonJettonDecimals).Equal(principal) || q.IndependentJettonAtoms != 0 {
		return 0, errors.New("incorrect Jetton merchandise refund")
	}
	const refundQueryBit uint64 = 1 << 63
	return query ^ refundQueryBit, nil
}

func (p TONMerchantReturn) Signed(q DepositPreview, key ed25519.PrivateKey, stored string) (sig, bodyHash string, wire []byte, err error) {
	if q.TON == nil || q.MerchantOrderIdx == "" || p.SentNano <= 0 {
		return "", "", nil, errors.New("missing merchant return terms")
	}
	platform, err := tonQuotedWallet(q.FeePayer, q.TON.PlatformKey, p.Seqno)
	if err != nil {
		return "", "", nil, err
	}
	payer, err := tonQuotedWallet(q.WalletAddress, q.TON.UserKey, q.TON.UserSeqno)
	if err != nil {
		return "", "", nil, err
	}
	payment := tonnative.Transfer(payer.addr, big.NewInt(p.SentNano))
	if q.AssetID == TONDepositTestUSDT {
		r, err := q.TONRelay(nil, nil)
		if err != nil {
			return "", "", nil, err
		}
		query, err := p.JettonQuery(q)
		if err != nil || p.JettonAtoms <= 0 || p.SentNano != TONJettonTransferNano {
			return "", "", nil, errors.New("incorrect Jetton return terms")
		}
		payment, err = merchantJettonTransfer(address.MustParseRawAddr(r.Jetton.ReceiverWallet), payer.addr, platform.addr, big.NewInt(p.JettonAtoms), query)
		if err != nil {
			return "", "", nil, err
		}
	} else if q.AssetID != TONTestnetNative || p.JettonAtoms != 0 || p.FullUSDTRefund {
		return "", "", nil, errors.New("incorrect native return terms")
	}
	payload, _, err := p.external(platform.addr, payment, make([]byte, ed25519.SignatureSize))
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
	_, external, err := p.external(platform.addr, payment, signature)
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
	if err != nil || !cap.IsPositive() || q.MerchantOrderIdx == "" || q.TON == nil || due <= 0 {
		return p, errors.New("invalid TON merchant change authorization")
	}
	switch q.AssetID {
	case TONTestnetNative:
		if q.IndependentTONReturnNano != 0 {
			if due != q.IndependentTONReturnNano {
				return p, errors.New("TON refund must return the exact independent receipt")
			}
		} else if decimal.New(due, -9).GreaterThan(decimal.RequireFromString(q.MaxGas)) {
			return p, errors.New("native change exceeds original fee")
		}
	case TONDepositTestUSDT:
		if q.IndependentJettonAtoms != 0 {
			if due != q.IndependentJettonAtoms {
				return p, errors.New("USDT refund must return the exact independent receipt")
			}
			break
		}
		_, maximum, err := q.merchantJettonAmounts()
		if err != nil || decimal.New(due, -tonJettonDecimals).GreaterThan(maximum) {
			return p, errors.New("Jetton change exceeds original fee")
		}
	default:
		return p, errors.New("unsupported merchant return asset")
	}
	n, _, err := s.tonTestnet()
	if err != nil {
		return p, err
	}
	route, err := newTONDepositRoute(c, n)
	if err != nil {
		return p, err
	}
	return s.checkTONReturn(ctx, n, route, q, due, cap, original)
}

// CheckMerchantTONRefund uses a separately authorized merchant budget.
// The payment's change grant is never used to refund its principal.
func (s *Service) CheckMerchantTONRefund(ctx context.Context, q DepositPreview, budget int64, original *TONMerchantReturn) (TONMerchantReturn, error) {
	principal, err := q.MerchantTONPrincipal()
	if err != nil || !s.SupportsMerchantTONPreview() || budget <= 0 || !principal.Shift(9).BigInt().IsInt64() {
		return TONMerchantReturn{}, errors.New("invalid TON merchant refund authorization")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	return s.checkTONReturn(ctx, s.quotes.assets[TONTestnetNative].network, s.quotes.ton[TONTestnetNative], q, principal.Shift(9).IntPart(), decimal.New(budget, -9), original)
}

func (s *Service) checkTONReturn(ctx context.Context, n Network, route *tonDepositRoute, q DepositPreview, due int64, cap decimal.Decimal, original *TONMerchantReturn) (TONMerchantReturn, error) {
	var p TONMerchantReturn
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
	if q.AssetID == TONDepositTestUSDT {
		return s.checkMerchantJettonReturn(ctx, n, route.emulator, src, dst, q, due, cap, original, at)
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
		return TONMerchantReturn{Seqno: uint32(src.seqno), ValidUntil: uint32(at.Add(tonRelayValidity).Unix()), SentNano: quote.sent.Shift(9).IntPart()}, nil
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

func merchantJettonTransfer(wallet, payer, platform *address.Address, atoms *big.Int, query uint64) (*tlb.InternalMessage, error) {
	return tonnative.JettonTransfer(wallet, payer, platform, atoms, big.NewInt(TONJettonTransferNano), big.NewInt(tonJettonForwardNano), query)
}

// The original emulation fixes the return query ID before the payer signs.
func (q DepositPreview) MerchantReturnQuery() (uint64, error) {
	if q.IndependentJettonAtoms > 0 {
		// One failed checkout can have multiple distinct independent receipts.
		if len(q.IndependentJettonReceipt) != 64 {
			return 0, errors.New("missing independent USDT receipt hash")
		}
		return strconv.ParseUint(q.IndependentJettonReceipt[:16], 16, 64)
	}
	if len(q.EmulatedMessageHash) != 64 {
		return 0, errors.New("missing original merchant message digest")
	}
	return strconv.ParseUint(q.EmulatedMessageHash[:16], 16, 64)
}

func (s *Service) checkMerchantJettonReturn(ctx context.Context, n Network, emulator Endpoint, src, dst tonW5Account, q DepositPreview, due int64, cap decimal.Decimal, original *TONMerchantReturn, at time.Time) (TONMerchantReturn, error) {
	plan := TONMerchantReturn{Seqno: uint32(src.seqno), ValidUntil: uint32(at.Add(tonRelayValidity).Unix()), SentNano: TONJettonTransferNano, JettonAtoms: due}
	if original != nil {
		plan = *original
		if plan.Seqno != uint32(src.seqno) || time.Now().Unix() >= int64(plan.ValidUntil) || plan.JettonAtoms != due || plan.SentNano != TONJettonTransferNano {
			return plan, errors.New("original Jetton return differs or expired")
		}
	}
	token, err := s.tonDepositJetton(ctx, n, emulator, src.addr, dst.addr)
	if err != nil {
		return plan, err
	}
	if token.balance.LessThan(decimal.New(due, -tonJettonDecimals)) {
		return plan, errors.New("insufficient platform Jettons for return")
	}
	query, err := q.MerchantReturnQuery()
	if err != nil {
		return plan, err
	}
	atoms := big.NewInt(due)
	cost, err := s.emulateMerchantJettonReturn(ctx, n, emulator, src, dst, "active", *token, plan, query, atoms, at)
	if err != nil {
		return plan, err
	}
	if q.IndependentJettonAtoms > 0 && cost.reserve.GreaterThan(decimal.New(q.IndependentReserveCapNano, -9)) {
		return plan, errors.New("Jetton reserve exceeds independent refund authorization")
	}
	if cost.network.Add(cost.reserve).GreaterThan(cap) {
		return plan, errors.New("Jetton return exceeds remaining network and funding budget")
	}
	return plan, nil
}
