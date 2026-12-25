package chainassets

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

type TONDepositTerms struct {
	SeparatePlatformStorage                 bool   `json:",omitempty"`
	SenderPaidGas                           string `json:",omitempty"`
	JettonWalletCode                        string `json:",omitempty"`
	SimulatedGas                            string
	UserKey, PlatformKey, AuthorizationHash string
	UserSeqno, PlatformSeqno, ValidUntil    uint32
}

type TONJettonRelay struct {
	SenderWallet, ReceiverWallet, PaymentHash, InternalHash, NotificationHash, ExcessHash string
}

func TONJettonPaymentKey(sender, body string) string {
	sum := sha256.Sum256([]byte(sender + "/" + body))
	return hex.EncodeToString(sum[:])
}

type TONDepositRelay struct {
	NativePaymentHash                         string
	W5AdvanceNano                             uint32
	RelayAttachedNano                         int64
	SeparatePlatformStorage                   bool
	Jetton                                    *TONJettonRelay
	Wire                                      []byte
	UserDigest, PlatformDigest                []byte
	AuthHash, DispatchHash, Sender, Recipient string
	Atoms                                     *big.Int
	platform                                  tonW5Account
	validUntil                                uint32
}

// The standard, extension-free W5 state before and after accepting this
// signed dispatch. A skipped send alone does not prove the request was used.
func (r TONDepositRelay) PlatformDispatchStates(blockTime int64) (code, before, after string, err error) {
	return w5DispatchStates(r.platform, r.validUntil, blockTime)
}

func w5DispatchStates(w tonW5Account, validUntil uint32, blockTime int64) (code, before, after string, err error) {
	if len(w.key) != ed25519.PublicKeySize || w.seqno == 0 || w.seqno >= math.MaxUint32 || blockTime >= int64(validUntil) {
		return "", "", "", errors.New("invalid TON platform sequence or dispatch time")
	}
	init, err := wallet.GetStateInit(w.key, wallet.ConfigV5R1Final{NetworkGlobalID: tonTestnetGlobalID}, 0)
	if err != nil {
		return "", "", "", err
	}
	state := func(seq uint64) string {
		data := cell.BeginCell().MustStoreBoolBit(true).MustStoreUInt(seq, 32).MustStoreUInt(tonW5ID, 32).MustStoreSlice(w.key, 256).MustStoreBoolBit(false).EndCell()
		return hex.EncodeToString(data.Hash())
	}
	return hex.EncodeToString(init.Code.Hash()), state(w.seqno), state(w.seqno + 1), nil
}

func (r TONDepositRelay) MatchesNativeBody(body *cell.Cell) bool {
	if body == nil {
		return false
	}
	if r.NativePaymentHash == "" {
		return body.BitsSize() == 0 && body.RefsNum() == 0
	}
	return hex.EncodeToString(body.Hash()) == r.NativePaymentHash
}

func (q DepositPreview) TONOrderDigest() [32]byte {
	if q.MerchantOrderIdx != "" && q.CombinedBalanceUSD != "" && q.AssetID == TONTestnetNative {
		return sha256.Sum256([]byte(strings.Join([]string{"DexWallet/combined-ton/1", q.MerchantOrderIdx, q.QuoteIdx, q.TON.AuthorizationHash, q.EmulatedMessageHash, q.CombinedBalanceUSD, q.TargetUSD, q.GasUSDPerCoin, q.TONFailureFeeCapUSD, q.TONChangeBudget, q.TONChangeCapUSD, strconv.FormatInt(q.ExpiresAt, 10)}, "/")))
	}
	if q.MerchantOrderIdx != "" && q.AssetID == TONDepositTestUSDT {
		parts := []string{"DexWallet/merchant-ton-usdt/1", q.MerchantOrderIdx, q.QuoteIdx, q.AssetID, q.TON.AuthorizationHash, q.EmulatedMessageHash, q.TargetUSD, q.USDPerCoin, q.GasUSDPerCoin, q.PayQuantity, q.MaxGas, q.EstimatedSenderPaidGas, q.TONFailureFeeCapUSD, q.TONChangeReserve, q.TONChangeBudget, q.TONChangeCapUSD, strconv.FormatInt(q.ExpiresAt, 10)}
		if q.CombinedBalanceUSD != "" {
			parts[0] = "DexWallet/combined-ton-usdt/1"
			parts = append(parts, q.CombinedBalanceUSD)
		}
		return sha256.Sum256([]byte(strings.Join(parts, "/")))
	}
	if q.MerchantOrderIdx != "" {
		return sha256.Sum256([]byte(strings.Join([]string{"DexWallet/merchant-ton/1", q.MerchantOrderIdx, q.QuoteIdx, q.TON.AuthorizationHash, q.EmulatedMessageHash, q.TargetUSD, q.GasUSDPerCoin, q.TONFailureFeeCapUSD, q.TONChangeBudget, q.TONChangeCapUSD, strconv.FormatInt(q.ExpiresAt, 10)}, "/")))
	}
	asset := "ton-testnet/ton"
	if q.AssetID == TONDepositTestUSDT {
		asset = q.AssetID
	}
	scope := "self-deposit/" + q.QuoteIdx
	if b := q.Beneficiary; b != nil {
		scope = "beneficiary-deposit/" + q.QuoteIdx + "/" + b.Idx
	}
	if q.TONFailureFeeCapUSD != "" {
		return sha256.Sum256([]byte("DexWallet/2/" + asset + "/" + scope + "/" + q.TON.AuthorizationHash + "/" + q.EmulatedMessageHash + "/" + q.GasUSDPerCoin + "/" + q.TONFailureFeeCapUSD))
	}
	return sha256.Sum256([]byte("DexWallet/1/" + asset + "/" + scope + "/" + q.TON.AuthorizationHash))
}

func tonQuotedWallet(raw, key string, seq uint32) (tonW5Account, error) {
	var a tonW5Account
	b, err := hex.DecodeString(key)
	if err != nil || len(b) != ed25519.PublicKeySize || seq == 0 {
		return a, errors.New("invalid testnet W5 terms")
	}
	init, err := wallet.GetStateInit(b, wallet.ConfigV5R1Final{NetworkGlobalID: tonTestnetGlobalID}, 0)
	if err != nil {
		return a, err
	}
	normalized, err := normalizeAddress(Network{ID: TONTestnet, Family: TON, Testnet: true}, raw)
	addr := init.CalcAddress(0)
	if err != nil || addr.StringRaw() != normalized {
		return a, errors.New("TON key differs from quoted W5")
	}
	return tonW5Account{addr: addr, seqno: uint64(seq), key: b}, nil
}

// The platform signature and emulated message hash bind the full attachment.
func (q DepositPreview) tonW5Advance() (uint32, error) {
	if !rateSyntax.MatchString(q.RelayAttached) {
		return 0, errors.New("invalid quoted TON relay attachment")
	}
	attachment, _ := decimal.NewFromString(q.RelayAttached)
	nano := attachment.Shift(9)
	if q.AssetID == TONDepositTestUSDT {
		nano = nano.Sub(decimal.NewFromInt(tonJettonActionNano))
	}
	if !nano.IsInteger() || !nano.IsPositive() || nano.GreaterThan(decimal.NewFromInt(TONDepositAttachmentNano)) {
		return 0, errors.New("quoted TON W5 advance outside supported range")
	}
	return uint32(nano.IntPart()), nil
}

// An empty signature builds a digest for signing. A supplied signature must
// authenticate the exact same W5 payload before its wire or body hash is used.
func (q DepositPreview) TONRelay(userSig, platformSig []byte) (TONDepositRelay, error) {
	var r TONDepositRelay
	if b := q.Beneficiary; b != nil && (b.UserID <= 0 || b.Idx == "") {
		return r, errors.New("invalid TON deposit beneficiary")
	}
	t := q.TON
	scale := 9
	isToken := q.AssetID == TONDepositTestUSDT
	if isToken {
		scale = tonJettonDecimals
	}
	if t == nil || (!isToken && q.AssetID != tonDepositAsset) || q.GasAssetID != tonDepositAsset || q.PayDecimals != scale || q.GasDecimals != 9 || !q.WalletFeePreview || q.Recipient != q.FeePayer || q.MaxGas != q.EstimatedGas || int64(t.ValidUntil)*1000 <= q.ExpiresAt || !rateSyntax.MatchString(q.PayQuantity) {
		return r, errors.New("confirmed TON relay quote required")
	}
	advance, err := q.tonW5Advance()
	if err != nil {
		return r, err
	}
	user, err := tonQuotedWallet(q.WalletAddress, t.UserKey, t.UserSeqno)
	if err != nil {
		return r, err
	}
	sponsor, err := tonQuotedWallet(q.FeePayer, t.PlatformKey, t.PlatformSeqno)
	if err != nil {
		return r, err
	}
	amount, _ := decimal.NewFromString(q.PayQuantity)
	var token *tonDepositJetton
	if isToken {
		code, err := tonDepositCell(t.JettonWalletCode)
		if err != nil || base64.StdEncoding.EncodeToString(code.Hash()) != TONTestUSDTWalletCode {
			return r, errors.New("invalid quoted test Jetton code")
		}
		master := address.MustParseRawAddr(TONDepositTestMaster)
		token = &tonDepositJetton{sender: TONStablecoinWalletAddress(user.addr, master, code), receiver: TONStablecoinWalletAddress(sponsor.addr, master, code)}
	} else if t.JettonWalletCode != "" {
		return r, errors.New("unexpected Jetton code")
	}
	nanos := amount.Shift(int32(scale))
	if !nanos.IsInteger() || !nanos.IsPositive() || nanos.BigInt().BitLen() > 120 || user.addr.Equals(sponsor.addr) {
		return r, errors.New("invalid TON deposit amount or payer")
	}
	if (len(userSig) != 0 && len(userSig) != 64) || (len(platformSig) != 0 && len(platformSig) != 64) {
		return r, errors.New("invalid W5 signature length")
	}
	blank := make([]byte, 64)
	paymentBody := cell.BeginCell().EndCell()
	var nativeHash string
	if q.tonGap != nil {
		paymentBody, err = q.tonGap.body()
		if err != nil {
			return r, err
		}
		if !isToken && q.tonGap.memo != "" {
			nativeHash = hex.EncodeToString(paymentBody.Hash())
		}
	} else if q.MerchantOrderIdx != "" {
		if q.Beneficiary != nil {
			return r, errors.New("invalid TON merchant scope")
		}
		paymentBody, err = tonMerchantComment(q.MerchantOrderIdx)
		if err != nil {
			return r, err
		}
		if !isToken {
			nativeHash = hex.EncodeToString(paymentBody.Hash())
		}
	}
	unsigned, err := buildScopedTONRelay(user, sponsor, token, nanos.BigInt(), t.ValidUntil, advance, paymentBody, blank, blank, q.tonGap)
	if err != nil {
		return r, err
	}
	if hex.EncodeToString(unsigned.external.Hash()) != q.EmulatedMessageHash || hex.EncodeToString(unsigned.userPayload.Hash()) != t.AuthorizationHash {
		return r, errors.New("TON relay differs from original emulation")
	}
	us, ps := userSig, platformSig
	if len(us) == 0 {
		us = blank
	} else if !ed25519.Verify(user.key, unsigned.userPayload.Hash(), us) {
		return r, errors.New("invalid TON user authorization")
	}
	if len(ps) == 0 {
		ps = blank
	}
	m, err := buildScopedTONRelay(user, sponsor, token, nanos.BigInt(), t.ValidUntil, advance, paymentBody, us, ps, q.tonGap)
	if err != nil {
		return r, err
	}
	if len(platformSig) > 0 && (len(userSig) == 0 || !ed25519.Verify(sponsor.key, m.platformPayload.Hash(), ps)) {
		return r, errors.New("invalid TON platform signature")
	}
	var jr *TONJettonRelay
	if token != nil {
		internal, notice, excess := tonRelayBodies(m.queryID, nanos.BigInt(), user.addr, sponsor.addr, m.forwardedMemo)
		jr = &TONJettonRelay{token.sender.StringRaw(), token.receiver.StringRaw(), hex.EncodeToString(m.paymentBody.Hash()), hex.EncodeToString(internal.Hash()), hex.EncodeToString(notice.Hash()), hex.EncodeToString(excess.Hash())}
	}
	return TONDepositRelay{NativePaymentHash: nativeHash, W5AdvanceNano: advance, RelayAttachedNano: m.relayNano, SeparatePlatformStorage: t.SeparatePlatformStorage, Jetton: jr, Wire: m.external.ToBOC(), UserDigest: m.userPayload.Hash(), PlatformDigest: m.platformPayload.Hash(), AuthHash: hex.EncodeToString(m.authorization.Hash()), DispatchHash: hex.EncodeToString(m.dispatch.Hash()), Sender: user.addr.StringRaw(), Recipient: sponsor.addr.StringRaw(), Atoms: nanos.BigInt(), platform: sponsor, validUntil: t.ValidUntil}, nil
}

func (s *Service) CheckTONDeposit(ctx context.Context, q DepositPreview, userSig, platformSig []byte) error {
	route := s.quotes.ton[q.AssetID]
	if !s.quotes.tonExecution[q.AssetID] || route == nil || route.platform != q.FeePayer {
		return apperror.New(apperror.Unprocessable, errors.New("TON testnet deposit route disabled or changed"))
	}
	return s.checkTONRelay(ctx, q, userSig, platformSig, route)
}

// RecheckTONRelay is used by the single-order test operator. Only settlement
// reads the locked price; a broadcast uses this explicitly pinned test route.
func (s *Service) RecheckTONRelay(ctx context.Context, q DepositPreview, userSig, platformSig []byte, c TONDepositFeeConfig) error {
	n, _, err := s.tonTestnet()
	if err != nil {
		return err
	}
	route, err := newTONDepositRoute(c, n)
	if err != nil {
		return err
	}
	if route.platform != q.FeePayer {
		return errors.New("operator TON collection address differs from the confirmed quote")
	}
	return s.checkTONRelay(ctx, q, userSig, platformSig, route)
}
func (s *Service) checkTONRelay(ctx context.Context, q DepositPreview, userSig, platformSig []byte, route *tonDepositRoute) error {
	r, err := q.TONRelay(userSig, platformSig)
	if err != nil {
		return err
	}
	now := time.Now()
	if now.Unix() >= int64(q.TON.ValidUntil) {
		return apperror.New(apperror.Conflict, errors.New("TON relay expired"))
	}
	n, _, err := s.tonTestnet()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	user, err := s.tonDepositWallet(ctx, n, route.emulator, r.Sender)
	if err != nil {
		return err
	}
	sponsor, err := s.tonDepositWallet(ctx, n, route.emulator, r.Recipient)
	if err != nil {
		return err
	}
	pay := decimal.NewFromBigInt(r.Atoms, -int32(q.PayDecimals))
	balance := user.balance
	var token *tonDepositJetton
	if r.Jetton != nil {
		token, err = s.tonDepositJetton(ctx, n, route.emulator, user.addr, sponsor.addr)
		if err != nil {
			return err
		}
		if token.sender.StringRaw() != r.Jetton.SenderWallet || token.receiver.StringRaw() != r.Jetton.ReceiverWallet {
			return errors.New("quoted Jetton wallets changed")
		}
		balance = token.balance
	}
	if user.seqno != uint64(q.TON.UserSeqno) || sponsor.seqno != uint64(q.TON.PlatformSeqno) {
		return apperror.New(apperror.Conflict, errors.New("TON W5 sequence changed"))
	}
	if balance.LessThan(pay) {
		return apperror.New(apperror.InsufficientBalance, nil)
	}
	if len(platformSig) == 0 && q.tonGap == nil {
		return nil
	}
	at, err := s.tonDepositHead(ctx, n, route.emulator, time.Now)
	if err != nil {
		return err
	}
	// Signatures have been checked locally. An emulator must never receive a spendable authorization.
	m, err := buildTONPreflight(user, sponsor, token, r.Atoms, q.TON.ValidUntil, r.W5AdvanceNano, at, q.MerchantOrderIdx, q.tonGap)
	if err != nil {
		return err
	}
	trace, err := s.emulateTONDeposit(ctx, n, route.emulator, m)
	if err != nil {
		return err
	}
	b, err := trace.budget(m, user, sponsor, token, pay, at, q.TON.SeparatePlatformStorage)
	if errors.Is(err, errTONW5Advance) {
		return apperror.New(apperror.Conflict, err)
	}
	if err != nil {
		return err
	}
	return b.checkBroadcastBudget(q, sponsor.balance)
}

// Keep both transfer payloads identical to the quote. Different head times
// give the emulator distinct unsigned envelopes, even on a retry of one order.
func buildTONPreflightMessage(user, platform tonW5Account, token *tonDepositJetton, atoms *big.Int, deadline, advanceNano uint32, head time.Time, order string) (tonDepositMessage, error) {
	return buildTONPreflight(user, platform, token, atoms, deadline, advanceNano, head, order, nil)
}
func buildTONPreflight(user, platform tonW5Account, token *tonDepositJetton, atoms *big.Int, deadline, advanceNano uint32, head time.Time, order string, gap *tonGap) (tonDepositMessage, error) {
	var payerPlaceholder, platformPlaceholder [ed25519.SignatureSize]byte
	binary.BigEndian.PutUint64(platformPlaceholder[:8], uint64(head.Unix()))
	platformPlaceholder[len(platformPlaceholder)-1] = 0xff // Noncanonical Ed25519 scalar.
	body := cell.BeginCell().EndCell()
	if gap != nil {
		var err error
		body, err = gap.body()
		if err != nil {
			return tonDepositMessage{}, err
		}
	} else if order != "" {
		var err error
		body, err = tonMerchantComment(order)
		if err != nil {
			return tonDepositMessage{}, err
		}
	}
	return buildScopedTONRelay(user, platform, token, atoms, deadline, advanceNano, body, payerPlaceholder[:], platformPlaceholder[:], gap)
}

// Gross Jetton orders split the payer's fixed total between USDT sent and TON
// spent by the sending token wallet. The signed USDT amount cannot be adjusted.
func (q DepositPreview) TONDepositSenderFeeChanged(senderPaid decimal.Decimal) bool {
	return q.AssetID == TONDepositTestUSDT && (q.GrossUSD != "" || q.tonGap != nil) && senderPaid.String() != q.EstimatedSenderPaidGas
}

func (b tonDepositBudget) checkBroadcastBudget(q DepositPreview, platformBalance decimal.Decimal) error {
	cap, err := decimal.NewFromString(q.MaxGas)
	if err != nil {
		return err
	}
	cost := b.network
	if q.TON.SeparatePlatformStorage {
		cost = cost.Sub(b.platformStorage)
	}
	if cost.GreaterThan(cap) {
		return apperror.New(apperror.Conflict, fmt.Errorf("TON deposit fee %s exceeds confirmed maximum %s TON", cost, cap))
	}
	attached, err := decimal.NewFromString(q.RelayAttached)
	if err != nil {
		return err
	}
	if q.TONFailureFeeCapUSD != "" || q.tonGap != nil {
		advance, err := q.tonW5Advance()
		if err != nil {
			return err
		}
		funding := decimal.New(int64(advance), -9)
		if !rateSyntax.MatchString(q.RelaySurplus) {
			return errors.New("invalid quoted W5 remainder")
		}
		allowance, _ := decimal.NewFromString(q.RelaySurplus)
		if !allowance.Shift(9).IsInteger() || !allowance.LessThan(funding) {
			return errors.New("invalid quoted W5 remainder")
		}
		remaining := funding.Sub(b.execution)
		if remaining.IsNegative() || remaining.GreaterThan(allowance) {
			return apperror.New(apperror.Conflict, errors.New("TON W5 cost changed beyond quoted funding allowance; new quote required"))
		}
	}
	if required := attached.Add(b.dispatch); platformBalance.LessThan(required) {
		return fmt.Errorf("TON platform balance %s below required %s TON", platformBalance, required)
	}
	if q.TONDepositSenderFeeChanged(b.senderPaid) {
		return apperror.New(apperror.Conflict, fmt.Errorf("TON deposit sender wallet fee changed: quoted %s TON, simulated %s TON", q.EstimatedSenderPaidGas, b.senderPaid))
	}
	return nil
}

func (q DepositPreview) BindTONDeposit(userSig, orderSig string) (TONDepositRelay, error) {
	var r TONDepositRelay
	u, err := hex.DecodeString(userSig)
	if err != nil || len(u) != 64 {
		return r, errors.New("invalid TON user signature")
	}
	r, err = q.TONRelay(u, nil)
	if err != nil {
		return r, err
	}
	proof, err := hex.DecodeString(orderSig)
	key, _ := hex.DecodeString(q.TON.UserKey)
	digest := q.TONOrderDigest()
	if err != nil || !ed25519.Verify(key, digest[:], proof) {
		return r, errors.New("TON signature does not bind this order")
	}
	return r, nil
}

func (s *Service) AdmitTONDeposit(ctx context.Context, user int64, q DepositPreview, signature string) error {
	if q.Beneficiary != nil && !s.SupportsBeneficiaryDeposit(q.AssetID) {
		return apperror.New(apperror.Unprocessable, errors.New("TON beneficiary deposit disabled"))
	}
	if s.limiter == nil {
		return apperror.New(apperror.ServiceUnavailable, errors.New("TON deposit limiter missing"))
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return err
	}
	sig, err := hex.DecodeString(signature)
	if err != nil {
		return err
	}
	return s.CheckTONDeposit(ctx, q, sig, nil)
}
