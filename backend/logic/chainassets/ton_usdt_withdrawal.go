package chainassets

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/url"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/tonnative"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

func IsTONWithdrawalAsset(asset string) bool {
	return asset == TONTestnetNative || asset == TONDepositTestUSDT
}

type TONUSDTWithdrawalPreview struct {
	NetUSDT, NetworkFee, AccountFunding, Budget, DebitUSD, USDPerTON, USDPerUSDT decimal.Decimal
	FirstReceipt                                                                 bool
	Sender, Recipient, RecipientState, PublicKey, RateSource, RateVersion        string
	ExpiresAt                                                                    time.Time
	Seqno, Subwallet, ValidUntil                                                 uint32
	JettonWallet, PayloadHash                                                    string
}

func (s *Service) PreviewTONUSDTWithdrawal(ctx context.Context, user int64, c TONWithdrawalConfig, recipient, publicKey string, total decimal.Decimal) (TONUSDTWithdrawalPreview, error) {
	return s.previewTONUSDTTransfer(ctx, user, c, recipient, publicKey, total, time.Now, depositPreviewTTL)
}

// Approval, payout request and signing each require their own fresh simulation.
// Only the merchant's price authorization gets the longer window, never the
// rate source or the simulation used for signing.
const tonUSDTSettlementQuoteTTL = 2 * time.Minute

func (s *Service) PreviewTONUSDTSettlement(ctx context.Context, merchant int64, c TONWithdrawalConfig, recipient, publicKey string, total decimal.Decimal) (TONUSDTWithdrawalPreview, error) {
	return s.previewTONUSDTTransfer(ctx, merchant, c, recipient, publicKey, total, time.Now, tonUSDTSettlementQuoteTTL)
}

func (s *Service) previewTONUSDTTransfer(ctx context.Context, user int64, c TONWithdrawalConfig, recipient, publicKey string, total decimal.Decimal, now func() time.Time, ttl time.Duration) (TONUSDTWithdrawalPreview, error) {
	var q TONUSDTWithdrawalPreview
	if !total.IsPositive() || !total.Equal(total.Truncate(2)) {
		return q, badTarget("expected positive USD to cents")
	}
	n := Network{ID: TONTestnet, Family: TON, Testnet: true}
	route, err := newTONDepositRoute(TONDepositFeeConfig{c.Treasury, c.TonAPIURL}, n)
	if err != nil || c.JettonFeeBudgetNano <= 0 || s.endpoints[TONTestnet].TestUSDTContract != TONDepositTestMaster || s.limiter == nil {
		return q, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("test USDT withdrawal preview disabled"))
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
	rates, err := s.depositPrices(ctx, TONDepositTestUSDT, now())
	if err != nil {
		return q, err
	}
	q.Budget = decimal.New(c.JettonFeeBudgetNano, -9)
	atoms, _ := total.Sub(q.Budget.Mul(rates.native)).Shift(tonJettonDecimals).QuoRem(rates.pay, 0)
	if !atoms.IsPositive() {
		return q, apperror.New(apperror.WithdrawalBudgetTooLow, fmt.Errorf("no USDT after reserving the TON fee budget"))
	}
	if atoms.BigInt().BitLen() > 120 {
		return q, badTarget("USDT exceeds Jetton transfer precision")
	}
	q, err = s.simulateTONUSDTTransfer(ctx, n, route, owner, key, atoms, q.Budget, now, ttl)
	if err != nil {
		return q, err
	}
	q.USDPerTON, q.USDPerUSDT, q.RateSource, q.RateVersion = rates.native, rates.pay, rates.source, rates.version
	q.DebitUSD = q.NetUSDT.Mul(rates.pay).Add(q.NetworkFee.Add(q.AccountFunding).Mul(rates.native)).Truncate(2)
	if rates.until.Before(q.ExpiresAt) {
		q.ExpiresAt = rates.until
	}
	if !now().Before(q.ExpiresAt) {
		return q, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("test USDT estimate expired"))
	}
	return q, nil
}

// TONSurplusRates bounds the refund authorization by the same live price
// window as deposits. Signing rechecks the transfer without repricing it.
func (s *Service) TONSurplusRates(ctx context.Context, user int64) (string, string, int64, error) {
	if s.limiter == nil || s.endpoints[TONTestnet].TestUSDTContract != TONDepositTestMaster {
		return "", "", 0, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return "", "", 0, err
	}
	r, err := s.depositPrices(ctx, TONDepositTestUSDT, time.Now())
	if err != nil {
		return "", "", 0, err
	}
	return r.native.String(), r.pay.String(), r.until.Unix(), nil
}

// CheckTONUSDTSettlement prices only the network work for the original
// token amount. A market price update cannot change an approved transfer.
func (s *Service) CheckTONUSDTSettlement(ctx context.Context, c TONWithdrawalConfig, recipient, publicKey string, atoms int64) (TONUSDTWithdrawalPreview, error) {
	var q TONUSDTWithdrawalPreview
	n := Network{ID: TONTestnet, Family: TON, Testnet: true}
	route, err := newTONDepositRoute(TONDepositFeeConfig{c.Treasury, c.TonAPIURL}, n)
	if err != nil || atoms <= 0 || c.JettonFeeBudgetNano <= 0 || s.endpoints[TONTestnet].TestUSDTContract != TONDepositTestMaster {
		return q, badTarget("invalid TON test USDT settlement")
	}
	owner, key, err := tonWithdrawalRecipient(n, route.platform, recipient, publicKey)
	if err != nil {
		return q, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	return s.simulateTONUSDTTransfer(ctx, n, route, owner, key, decimal.NewFromInt(atoms), decimal.New(c.JettonFeeBudgetNano, -9), time.Now, depositPreviewTTL)
}

func (s *Service) simulateTONUSDTTransfer(ctx context.Context, n Network, route *tonDepositRoute, owner string, key []byte, atoms, budget decimal.Decimal, now func() time.Time, ttl time.Duration) (TONUSDTWithdrawalPreview, error) {
	q := TONUSDTWithdrawalPreview{Budget: budget}
	head, err := s.tonDepositHead(ctx, n, route.emulator, now)
	if err != nil {
		return q, err
	}
	treasury, err := s.tonQuoteAccount(ctx, n, route.emulator, route.platform)
	if err != nil {
		return q, err
	}
	seq, id, err := treasury.withdrawalWallet(nil, true)
	if err != nil {
		return q, apperror.New(apperror.ServiceUnavailable, err)
	}
	dst, err := s.tonQuoteAccount(ctx, n, route.emulator, owner)
	if err != nil {
		return q, err
	}
	if _, _, err = dst.withdrawalWallet(key, false); err != nil {
		return q, err
	}
	from, to := address.MustParseRawAddr(route.platform), address.MustParseRawAddr(owner)
	token, err := s.tonDepositJetton(ctx, n, route.emulator, from, to)
	if err != nil {
		return q, apperror.New(apperror.ServiceUnavailable, err)
	}
	q.NetUSDT = atoms.Shift(-tonJettonDecimals)
	if token.balance.LessThan(q.NetUSDT) || *treasury.Balance <= TONJettonTransferNano {
		return q, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("insufficient platform test USDT or TON inventory"))
	}
	until := uint32(head.Add(tonRelayValidity).Unix())
	query := uint64(until)
	payment, err := tonnative.JettonTransfer(token.sender, to, from, atoms.BigInt(), big.NewInt(TONJettonTransferNano), big.NewInt(tonJettonForwardNano), query)
	if err != nil {
		return q, err
	}
	payload, err := tonnative.Payload(id, until, seq, payment)
	if err != nil {
		return q, err
	}
	external, _, err := tonnative.Envelope(from, payload, make([]byte, ed25519.SignatureSize))
	if err != nil {
		return q, err
	}
	var tr tonDepositTrace
	request := map[string]string{"boc": base64.StdEncoding.EncodeToString(external.ToBOC())}
	err = s.request(ctx, n, route.emulator, "/v2/traces/emulate", url.Values{"ignore_signature_check": {"true"}}, request, &tr)
	if err != nil {
		return q, apperror.New(apperror.ServiceUnavailable, err)
	}
	costs, err := token.withdrawalCosts(tr, external, payment.Body, from, to, dst.Status, query, atoms.BigInt(), head)
	if err != nil {
		return q, apperror.New(apperror.ServiceUnavailable, err)
	}
	if costs.dispatch.Add(decimal.New(TONJettonTransferNano, -9)).GreaterThan(decimal.New(*treasury.Balance, -9)) {
		return q, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("insufficient platform TON for dispatch"))
	}
	q.NetworkFee, q.AccountFunding, q.FirstReceipt = costs.network, costs.reserve, !token.receiverActive
	spent := q.NetworkFee.Add(q.AccountFunding)
	if spent.GreaterThan(q.Budget) {
		return q, apperror.New(apperror.ServiceUnavailable, ErrTONWithdrawalFeeBudget)
	}
	q.Sender, q.Recipient, q.RecipientState, q.PublicKey = route.platform, owner, dst.Status, hex.EncodeToString(key)
	q.Seqno, q.Subwallet, q.ValidUntil = seq, id, until
	q.JettonWallet, q.PayloadHash = token.sender.StringRaw(), hex.EncodeToString(payload.Hash())
	q.ExpiresAt = head.Add(ttl)
	return q, nil
}

func txFee(tx tlb.Transaction) decimal.Decimal {
	return decimal.NewFromBigInt(tx.TotalFees.Coins.Nano(), -9)
}
func txStorage(tx tlb.Transaction) (decimal.Decimal, error) {
	sp := tx.Description.(tlb.TransactionDescriptionOrdinary).StoragePhase
	if sp == nil {
		return decimal.Zero, invalid("missing platform storage phase")
	}
	fee := decimal.NewFromBigInt(sp.StorageFeesCollected.Nano(), -9)
	if fee.GreaterThan(txFee(tx)) {
		return decimal.Zero, invalid("storage exceeds transaction fee")
	}
	return fee, nil
}

func (token *tonDepositJetton) withdrawalCosts(tr tonDepositTrace, external, body *cell.Cell, from, to *address.Address, ownerState string, query uint64, atoms *big.Int, head time.Time) (tonDepositBudget, error) {
	var b tonDepositBudget
	root, err := tr.transaction(from, 1, head, tonSendStep)
	if err != nil {
		return b, err
	}
	ext, ok := root.IO.In.Msg.(*tlb.ExternalMessage)
	if !ok {
		return b, invalid("missing withdrawal external message")
	}
	input, err := tlb.ToCell(ext)
	if err != nil || !bytes.Equal(input.Hash(), external.Hash()) {
		return b, invalid("different Jetton payout authorization")
	}
	branch := tr.Children[0]
	sender, err := branch.transaction(token.sender, 1, head, tonSendStep)
	if err != nil {
		return b, err
	}
	fwd, err := tonDepositLeg(root, sender, from, token.sender, decimal.New(TONJettonTransferNano, -9), true, body)
	if err != nil {
		return b, err
	}
	b.dispatch = txFee(root).Add(fwd)
	dest := branch.Children[0]
	recv, err := dest.transaction(token.receiver, 2, head, tonReceiveJettons)
	if err != nil {
		return b, err
	}
	if (recv.OrigStatus == tlb.AccountStatusActive) != token.receiverActive {
		return b, invalid("Jetton wallet state changed")
	}
	internal, notify, excess := TONJettonReceiptBodies(query, atoms, from, from)
	in, err := linkedTONMessage(sender, recv, token.sender, token.receiver, true, internal)
	if err != nil {
		return b, err
	}
	if in.StateInit == nil {
		return b, invalid("missing recipient Jetton StateInit")
	}
	init, err := tlb.ToCell(in.StateInit)
	if err != nil || !bytes.Equal(init.Hash(), token.receiver.Data()) {
		return b, invalid("mismatched recipient Jetton StateInit")
	}
	// Platform cost includes its sending wallet and its Jetton wallet. The 0.05 TON
	// advance moves between these accounts and cancels from their combined debit.
	forward := decimal.NewFromBigInt(in.Amount.Nano(), -9)
	cost := b.dispatch.Add(txFee(sender)).Add(decimal.NewFromBigInt(in.FwdFee.Nano(), -9)).Add(forward)
	for _, tx := range []tlb.Transaction{root, sender} {
		storage, e := txStorage(tx)
		if e != nil {
			return b, e
		}
		cost = cost.Sub(storage)
	}
	used := txFee(recv)
	var gotNotice, gotRefund bool
	for _, leaf := range dest.Children {
		// Identify each outgoing message by checking the receiver, payload and
		// complete parent/child link. The RPC's child order is immaterial.
		tx, err := leaf.readTransaction(0)
		if err != nil {
			return b, err
		}
		isRefund := bytes.Equal(tx.AccountAddr, from.Data())
		target, step, expected := to, tonNotifyOwner, notify
		if isRefund {
			target, step, expected = from, tonSendStep, excess
		} else if ownerState != "active" {
			step = tonNotifyUndeployed
		}
		_, err = checkTONTraceStep(tx, target, 0, head, step)
		if err != nil {
			return b, err
		}
		m, err := linkedTONMessage(recv, tx, token.receiver, target, false, expected)
		if err != nil {
			return b, err
		}
		if m.StateInit != nil || m.Amount.Nano().Sign() <= 0 {
			return b, invalid("invalid Jetton refund or notification")
		}
		value := decimal.NewFromBigInt(m.Amount.Nano(), -9)
		used = used.Add(value).Add(decimal.NewFromBigInt(m.FwdFee.Nano(), -9))
		if isRefund {
			if gotRefund {
				return b, invalid("duplicate Jetton excess")
			}
			gotRefund = true
			storage, e := txStorage(tx)
			if e != nil {
				return b, e
			}
			cost = cost.Sub(value).Add(txFee(tx)).Sub(storage)
		} else {
			if gotNotice || m.Amount.Nano().Cmp(big.NewInt(tonJettonForwardNano)) != 0 {
				return b, invalid("incorrect Jetton notification")
			}
			// Forwarded TON belongs to the recipient owner. The notification's
			// value and any costs paid by that owner are outside the user's fee.
			cost = cost.Sub(value)
			gotNotice = true
		}
	}
	if !gotNotice || !gotRefund {
		return b, invalid("incomplete Jetton delivery")
	}
	b.reserve = decimal.Max(decimal.Zero, forward.Sub(used))
	b.network = cost.Sub(b.reserve)
	if !b.network.IsPositive() {
		return b, invalid("invalid Jetton withdrawal cost")
	}
	return b, nil
}
