package chainassets

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/tonnative"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

// FeeBudgetNano is an operator-configured ceiling in nanoton for this test channel.
type TONWithdrawalConfig struct {
	Treasury, TonAPIURL string
	FeeBudgetNano       int64
	JettonFeeBudgetNano int64 `json:",optional"`
}

func (c TONWithdrawalConfig) Check() error {
	if c.FeeBudgetNano <= 0 || c.JettonFeeBudgetNano < 0 {
		return fmt.Errorf("positive TON withdrawal fee budget required")
	}
	_, err := c.TreasuryAddress()
	return err
}

func (c TONWithdrawalConfig) TreasuryAddress() (string, error) {
	route, err := newTONDepositRoute(TONDepositFeeConfig{c.Treasury, c.TonAPIURL}, Network{Family: TON, Testnet: true})
	if err != nil {
		return "", err
	}
	return route.platform, nil
}

var ErrTONWithdrawalFeeBudget = errors.New("TON sending fee exceeds the authorized budget")

type TONWithdrawalPreview struct {
	Seqno, Subwallet, ValidUntil                              uint32
	Sender, Recipient, RecipientState, PublicKey              string
	Sent, EstimatedGain, RecipientFee, PlatformFee, FeeBudget decimal.Decimal
	EstimatedDebitUSD, USDPerTON                              decimal.Decimal
	RateVersion, RateSource                                   string
	ExpiresAt                                                 time.Time
}

func (s *Service) PreviewTONWithdrawal(ctx context.Context, user int64, c TONWithdrawalConfig, recipient, publicKey string, totalUSD decimal.Decimal) (TONWithdrawalPreview, error) {
	return s.previewTONWithdrawal(ctx, user, c, recipient, publicKey, totalUSD, time.Now)
}

func (s *Service) previewTONWithdrawal(ctx context.Context, user int64, c TONWithdrawalConfig, recipient, publicKey string, totalUSD decimal.Decimal, now func() time.Time) (TONWithdrawalPreview, error) {
	var q TONWithdrawalPreview
	if !totalUSD.IsPositive() || !totalUSD.Equal(totalUSD.Truncate(2)) {
		return q, badTarget("expected positive USD to cents")
	}
	n := Network{ID: TONTestnet, Family: TON, Testnet: true}
	route, err := newTONDepositRoute(TONDepositFeeConfig{c.Treasury, c.TonAPIURL}, n)
	if err != nil || c.FeeBudgetNano <= 0 || s.limiter == nil {
		return q, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("invalid TON withdrawal configuration"))
	}
	owner, key, err := tonWithdrawalRecipient(n, route.platform, recipient, publicKey)
	if err != nil {
		return q, err
	}
	if err = s.limiter.Allow(ctx, user); err != nil {
		return q, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	rates, err := s.depositPrices(ctx, tonDepositAsset, now())
	if err != nil {
		return q, err
	}
	gross, _ := totalUSD.Shift(9).QuoRem(rates.pay, 0)
	nano := gross.Sub(decimal.NewFromInt(c.FeeBudgetNano))
	if !nano.IsPositive() {
		return q, apperror.New(apperror.WithdrawalBudgetTooLow, fmt.Errorf("TON fee budget exhausts withdrawal"))
	}
	if !nano.BigInt().IsInt64() {
		return q, apperror.New(apperror.Unprocessable, fmt.Errorf("TON amount outside payout range after fee budget"))
	}
	q, err = s.simulateTONTransfer(ctx, n, route, owner, key, nano, c.FeeBudgetNano, now)
	if err != nil {
		return q, err
	}
	q.USDPerTON, q.RateSource, q.RateVersion = rates.pay, rates.source, rates.version
	q.EstimatedDebitUSD = q.Sent.Add(q.PlatformFee).Mul(rates.pay).Truncate(2)
	if rates.until.Before(q.ExpiresAt) {
		q.ExpiresAt = rates.until
	}
	if !now().Before(q.ExpiresAt) {
		return q, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("TON estimate expired"))
	}
	return q, nil
}

func (s *Service) PreviewTONSurplus(ctx context.Context, user int64, c TONWithdrawalConfig, recipient, publicKey string, sentNano int64) (TONWithdrawalPreview, error) {
	if s.limiter == nil {
		return TONWithdrawalPreview{}, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return TONWithdrawalPreview{}, err
	}
	return s.CheckTONSettlement(ctx, c, recipient, publicKey, sentNano)
}

// CheckTONSettlement repeats the wallet and fee checks without repricing a confirmed transfer.
func (s *Service) CheckTONSettlement(ctx context.Context, c TONWithdrawalConfig, recipient, publicKey string, sentNano int64) (TONWithdrawalPreview, error) {
	var q TONWithdrawalPreview
	n := Network{ID: TONTestnet, Family: TON, Testnet: true}
	route, err := newTONDepositRoute(TONDepositFeeConfig{c.Treasury, c.TonAPIURL}, n)
	if err != nil || sentNano <= 0 || c.FeeBudgetNano <= 0 {
		return q, badTarget("invalid TON settlement terms")
	}
	owner, key, err := tonWithdrawalRecipient(n, route.platform, recipient, publicKey)
	if err != nil {
		return q, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	return s.simulateTONTransfer(ctx, n, route, owner, key, decimal.NewFromInt(sentNano), c.FeeBudgetNano, time.Now)
}

func (s *Service) simulateTONTransfer(ctx context.Context, n Network, route *tonDepositRoute, owner string, key []byte, nano decimal.Decimal, capNano int64, now func() time.Time) (TONWithdrawalPreview, error) {
	var q TONWithdrawalPreview
	head, err := s.tonDepositHead(ctx, n, route.emulator, now)
	if err != nil {
		return q, err
	}
	src, err := s.tonQuoteAccount(ctx, n, route.emulator, route.platform)
	if err != nil {
		return q, err
	}
	seqno, subwallet, err := src.withdrawalWallet(nil, true)
	if err != nil {
		return q, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("TON platform wallet: %w", err))
	}
	dst, err := s.tonQuoteAccount(ctx, n, route.emulator, owner)
	if err != nil {
		return q, err
	}
	if _, _, err = dst.withdrawalWallet(key, false); err != nil {
		return q, err
	}
	from, _ := address.ParseRawAddr(src.Address)
	to, _ := address.ParseRawAddr(owner)
	transfer := tonnative.Transfer(to, nano.BigInt())
	q.Seqno, q.Subwallet, q.ValidUntil = seqno, subwallet, uint32(head.Add(tonRelayValidity).Unix())
	payload, err := tonnative.Payload(subwallet, q.ValidUntil, seqno, transfer)
	if err != nil {
		return q, err
	}
	external, _, err := tonnative.Envelope(from, payload, make([]byte, ed25519.SignatureSize))
	if err != nil {
		return q, err
	}
	var trace tonDepositTrace
	err = s.request(ctx, n, route.emulator, "/v2/traces/emulate", url.Values{"ignore_signature_check": {"true"}}, map[string]string{"boc": base64.StdEncoding.EncodeToString(external.ToBOC())}, &trace)
	if err != nil {
		return q, apperror.New(apperror.ServiceUnavailable, err)
	}

	q.Sent = nano.Shift(-9)
	fees, err := trace.withdrawalFees(external, from, to, dst.Status, q.Sent, head)
	if err != nil {
		return q, apperror.New(apperror.ServiceUnavailable, err)
	}
	q.Sender, q.Recipient, q.PublicKey = route.platform, owner, hex.EncodeToString(key)
	q.RecipientState = dst.Status
	q.FeeBudget = decimal.New(capNano, -9)
	q.PlatformFee = fees.sender.Sub(fees.storage)
	q.RecipientFee = fees.recipient
	q.EstimatedGain = q.Sent.Sub(fees.recipient)
	if q.PlatformFee.GreaterThan(q.FeeBudget) {
		return q, apperror.New(apperror.ServiceUnavailable, ErrTONWithdrawalFeeBudget)
	}
	if q.PlatformFee.IsNegative() || q.Sent.Add(fees.sender).GreaterThan(decimal.New(*src.Balance, -9)) {
		return q, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("TON estimate exceeds fee or platform balance budget"))
	}
	if !q.EstimatedGain.IsPositive() {
		return q, apperror.New(apperror.WithdrawalBudgetTooLow, fmt.Errorf("recipient fees consume TON transfer"))
	}
	q.ExpiresAt = head.Add(depositPreviewTTL)
	return q, nil
}

// A wallet proof can be checked before revealing any original transfer.
// Use the same default V4R2 and testnet W5 addresses as the transfer simulator.
func TONTestnetWalletMatches(owner string, key ed25519.PublicKey) bool {
	if len(key) != ed25519.PublicKeySize {
		return false
	}
	v4, e4 := wallet.AddressFromPubKey(key, wallet.V4R2, wallet.DefaultSubwallet)
	w5, e5 := wallet.AddressFromPubKey(key, wallet.ConfigV5R1Final{NetworkGlobalID: tonTestnetGlobalID}, 0)
	return e4 == nil && owner == v4.StringRaw() || e5 == nil && owner == w5.StringRaw()
}

func tonWithdrawalRecipient(n Network, treasury, recipient, publicKey string) (string, []byte, error) {
	owner, err := normalizeAddress(n, recipient)
	if err != nil || !strings.HasPrefix(owner, "0:") || owner == treasury || owner == "0:"+strings.Repeat("0", 64) {
		return "", nil, badTarget("invalid TON withdrawal recipient")
	}
	var key []byte
	if publicKey != "" {
		if len(publicKey) != ed25519.PublicKeySize*2 {
			return "", nil, badTarget("expected 32-byte TON public key")
		}
		key, err = hex.DecodeString(publicKey)
		if err != nil {
			return "", nil, badTarget("expected TON wallet public key")
		}
	}
	return owner, key, nil
}

// The native send executor uses V4R2. Recipient wallets may also be default Testnet W5R1.
func (a tonQuoteAccount) withdrawalWallet(proof []byte, sender bool) (uint32, uint32, error) {
	if !sender && (a.Status == "nonexist" || a.Status == "uninit") {
		if TONTestnetWalletMatches(a.Address, proof) {
			return 0, 0, nil
		}
		return 0, 0, badTarget("undeployed TON wallet requires matching public key")
	}
	if a.Status != "active" {
		return 0, 0, badTarget("expected ordinary TON wallet")
	}
	code, err := tonDepositCell(a.Code)
	if err != nil {
		return 0, 0, apperror.New(apperror.ServiceUnavailable, err)
	}
	data, err := tonDepositCell(a.Data)
	if err != nil {
		return 0, 0, apperror.New(apperror.ServiceUnavailable, err)
	}
	d := data.BeginParse()
	var version wallet.VersionConfig = wallet.V4R2
	w5 := !sender && d.BitsLeft() == 1+32+32+256+1
	if w5 {
		if !d.MustLoadBoolBit() {
			return 0, 0, badTarget("unsupported W5 signing state")
		}
		version = wallet.ConfigV5R1Final{NetworkGlobalID: tonTestnetGlobalID}
	}
	if d.BitsLeft() != 32+32+256+1 || d.RefsNum() != 0 {
		return 0, 0, badTarget("unsupported TON wallet data")
	}
	seqno, id, key := uint32(d.MustLoadUInt(32)), uint32(d.MustLoadUInt(32)), d.MustLoadSlice(256)
	if d.MustLoadBoolBit() || sender && seqno == 0 || len(proof) > 0 && !bytes.Equal(proof, key) {
		return 0, 0, badTarget("unsupported TON wallet or key")
	}
	subwallet := id
	if w5 {
		if uint64(id) != tonW5ID {
			return 0, 0, badTarget("unsupported W5 wallet ID")
		}
		subwallet = 0
	}
	init, err := wallet.GetStateInit(key, version, subwallet)
	if err != nil {
		return 0, 0, err
	}
	if init.CalcAddress(0).StringRaw() != a.Address || !bytes.Equal(init.Code.Hash(), code.Hash()) {
		return 0, 0, badTarget("TON wallet derivation or code mismatch")
	}
	return seqno, id, nil
}

type tonWithdrawalCosts struct {
	sender, storage, recipient decimal.Decimal
}

func (t tonDepositTrace) withdrawalFees(external *cell.Cell, from, to *address.Address, recipientState string, sent decimal.Decimal, head time.Time) (tonWithdrawalCosts, error) {
	var fees tonWithdrawalCosts
	first, err := t.transaction(from, 1, head, tonSendStep)
	if err != nil {
		return fees, err
	}
	ext, ok := first.IO.In.Msg.(*tlb.ExternalMessage)
	if !ok {
		return fees, invalid("expected TON withdrawal external message")
	}
	in, err := tlb.ToCell(ext)
	if err != nil {
		return fees, err
	}
	if !bytes.Equal(in.Hash(), external.Hash()) {
		return fees, invalid("TON emulation does not match payout request")
	}
	step := tonCreditActive
	if recipientState != "active" {
		step = tonCreditUndeployed
	}
	last, err := t.Children[0].transaction(to, 0, head, step)
	if err != nil {
		return fees, err
	}
	if recipientState == "nonexist" && last.OrigStatus != tlb.AccountStatusNonExist || recipientState == "uninit" && last.OrigStatus != tlb.AccountStatusUninit {
		return fees, invalid("TON recipient state changed during emulation")
	}
	fwd, err := tonDepositLeg(first, last, from, to, sent, false, cell.BeginCell().EndCell())
	if err != nil {
		return fees, err
	}
	debited := first.Description.(tlb.TransactionDescriptionOrdinary)
	credited := last.Description.(tlb.TransactionDescriptionOrdinary).CreditPhase
	if last.IO.Out != nil || debited.StoragePhase == nil || debited.CreditPhase != nil || credited == nil ||
		credited.DueFeesCollected != nil || !credited.Credit.ExtraCurrencies.IsEmpty() || credited.Credit.Coins.Nano().Cmp(sent.Shift(9).BigInt()) != 0 {
		return fees, invalid("incomplete TON debit or recipient credit")
	}
	fees.sender = decimal.NewFromBigInt(first.TotalFees.Coins.Nano(), -9).Add(fwd)
	fees.storage = decimal.NewFromBigInt(debited.StoragePhase.StorageFeesCollected.Nano(), -9)
	fees.recipient = decimal.NewFromBigInt(last.TotalFees.Coins.Nano(), -9)
	return fees, nil
}
