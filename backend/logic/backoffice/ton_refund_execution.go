package backoffice

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/event"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// TONPayouts is available only in the isolated Testnet operator and tests.
// There is no signing or broadcast endpoint on the API server.
type TONPayouts struct {
	store         *store
	tx            *transaction.Runner
	accounts      *account.Service
	order, refund *idcodec.Codec
}

func NewTestnetTONPayouts(db *sql.DB, secret string) (*TONPayouts, error) {
	o, err := idcodec.New(secret, idcodec.MerchantOrder)
	if err != nil {
		return nil, err
	}
	r, err := idcodec.New(secret, idcodec.MerchantTONRefund)
	if err != nil {
		return nil, err
	}
	conn := sqlx.NewSqlConnFromDB(db)
	return &TONPayouts{&store{conn: conn}, transaction.New(db), account.New(am.NewUserAccountModel(conn)), o, r}, nil
}

type TONRefundNode interface {
	CheckMerchantTONUSDTRefund(context.Context, chainassets.DepositPreview, int64, int64, *chainassets.TONMerchantReturn) (chainassets.TONMerchantReturn, error)
	ReadTONJettonWithdrawalEvidence(context.Context, string, string) (chainassets.TONEvidence, error)
	ReadTONJettonWalletHistory(context.Context, string, uint64, uint64, int64) (*chainassets.TONJettonWalletHistory, error)
	CheckMerchantTONRefund(context.Context, chainassets.DepositPreview, int64, *chainassets.TONMerchantReturn) (chainassets.TONMerchantReturn, error)
	ReadTONSendEvidence(context.Context, string, string) (chainassets.TONEvidence, error)
	SubmitTON(context.Context, string, []byte) error
}

// The isolated Testnet signer pins the wallet, recipient, sequence and spending
// limits independently of the merchant's consent. Recovery never needs its key.
type TONRefundLimit struct {
	PrincipalUSDTAtoms, MaxFundingNano int64
	Sender, Recipient                  string
	PrincipalNano, MaxFeeNano          int64
	Seqno                              uint32
}

func (s *TONPayouts) FindTONRefund(ctx context.Context, idx string) (r model.MerchantTonRefund, err error) {
	id, err := s.refund.Decode(idx)
	if err != nil {
		return r, err
	}
	err = s.store.conn.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_ton_refund WHERE id=? AND submitted_at IS NOT NULL", id)
	return
}

func (s *TONPayouts) tonRefundSource(ctx context.Context, r model.MerchantTonRefund) (deposit.MerchantTONRefundSource, error) {
	order, err := model.NewMerchantOrderModel(s.store.conn).FindOne(ctx, r.OrderId)
	if err != nil {
		return deposit.MerchantTONRefundSource{}, err
	}
	return s.store.verifyTONSource(ctx, s.order, *order, r)
}

// RPC and emulation happen outside the lock. Only the current approved attempt
// can consume the reservation. A competing rejection or fee change invalidates it.
func (s *TONPayouts) lockTONRefundSource(ctx context.Context, m *store, r model.MerchantTonRefund) (model.MerchantOrder, deposit.MerchantTONRefundSource, error) {
	var source deposit.MerchantTONRefundSource
	order, err := m.lockRefundOrder(ctx, r.OrderId)
	if err != nil {
		return order, source, err
	}
	current, err := m.lastTONRefund(ctx, r.OrderId, true)
	if err != nil {
		return order, source, err
	}
	if current.Id != r.Id || current.State != r.State || current.BodyHash != r.BodyHash || current.MerchantNano != r.MerchantNano ||
		current.CombinedTonId != r.CombinedTonId || !current.BalanceUsd.Equal(r.BalanceUsd) ||
		current.FeeCapNano != r.FeeCapNano || current.UsdPerTon != r.UsdPerTon || current.PaymentHash != r.PaymentHash ||
		current.PrincipalUsdtAtoms != r.PrincipalUsdtAtoms || current.UsdPerUsdt != r.UsdPerUsdt || current.FundingCapNano != r.FundingCapNano ||
		current.PrincipalNano != r.PrincipalNano || current.Sender != r.Sender || current.Recipient != r.Recipient || !current.PrincipalUsd.Equal(r.PrincipalUsd) || !current.FeeCapUsd.Equal(r.FeeCapUsd) {
		return order, source, chainreceipt.ErrConflict
	}
	source, err = m.verifyTONSource(ctx, s.order, order, current)
	return order, source, err
}

// Signing and failure review must verify the reservation without consuming it.
func (s *TONPayouts) lockTONRefund(ctx context.Context, m *store, r model.MerchantTonRefund) (model.MerchantOrder, deposit.MerchantTONRefundSource, error) {
	order, source, err := s.lockTONRefundSource(ctx, m, r)
	if err != nil {
		return order, source, err
	}
	var held bool
	if err = m.conn.QueryRowCtx(ctx, &held, "SELECT refund_held_usd>=? FROM merchant_payable WHERE merchant_id=? FOR UPDATE", tonRefundHold(r), order.MerchantId); err != nil {
		return order, source, err
	}
	if !held {
		return order, source, errors.New("missing TON refund reservation")
	}
	return order, source, nil
}

func preflightTONRefund(ctx context.Context, node TONRefundNode, q chainassets.DepositPreview, r model.MerchantTonRefund, original *chainassets.TONMerchantReturn) (chainassets.TONMerchantReturn, error) {
	remaining := r.FeeCapNano - r.MerchantNano
	if r.PrincipalUsdtAtoms > 0 {
		return node.CheckMerchantTONUSDTRefund(ctx, q, remaining, r.FundingCapNano, original)
	}
	return node.CheckMerchantTONRefund(ctx, q, remaining, original)
}

func validTONRefundPlan(r model.MerchantTonRefund, p chainassets.TONMerchantReturn) bool {
	if r.PrincipalUsdtAtoms > 0 {
		return p.FullUSDTRefund && p.JettonAtoms == r.PrincipalUsdtAtoms && p.SentNano == chainassets.TONJettonTransferNano
	}
	return !p.FullUSDTRefund && p.JettonAtoms == 0 && p.SentNano >= r.PrincipalNano && p.SentNano-r.PrincipalNano <= r.FeeCapNano-r.MerchantNano
}

func (s *TONPayouts) SignTONRefund(ctx context.Context, node TONRefundNode, idx, previous string, key ed25519.PrivateKey, limit TONRefundLimit) (model.MerchantTonRefund, error) {
	r, err := s.FindTONRefund(ctx, idx)
	if err != nil {
		return r, err
	}
	remaining := r.FeeCapNano - r.MerchantNano
	if r.BodyHash != previous || (previous == "" && r.State != TONRefundApproved) || (previous != "" && r.State != TONRefundRetryReady) ||
		limit.PrincipalUSDTAtoms != r.PrincipalUsdtAtoms || r.FundingCapNano > limit.MaxFundingNano ||
		limit.Sender != r.Sender || limit.Recipient != r.Recipient || limit.PrincipalNano != r.PrincipalNano || remaining <= 0 || remaining > limit.MaxFeeNano {
		return r, chainreceipt.ErrConflict
	}
	source, err := s.tonRefundSource(ctx, r)
	if err != nil {
		return r, err
	}
	p, err := preflightTONRefund(ctx, node, source.Snapshot, r, nil)
	if err != nil {
		return r, err
	}
	if p.Seqno != limit.Seqno || !validTONRefundPlan(r, p) {
		return r, chainreceipt.ErrConflict
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		_, verified, e := s.lockTONRefund(ctx, s.store.session(tx), r)
		if e != nil {
			return e
		}
		if previous != "" {
			var seq int64
			if e = tx.QueryRowCtx(ctx, &seq, "SELECT seqno FROM merchant_ton_refund_attempt WHERE refund_id=? AND body_hash=? AND failure_json IS NOT NULL AND decided_at IS NOT NULL", r.Id, previous); e != nil {
				return e
			}
			if int64(p.Seqno) <= seq {
				return chainreceipt.ErrConflict
			}
		}
		if int64(p.ValidUntil) <= time.Now().Unix() {
			return chainreceipt.ErrConflict
		}
		sig, hash, _, e := p.Signed(verified.Snapshot, key, "")
		if e != nil {
			return e
		}
		if _, e = tx.ExecCtx(ctx, `INSERT INTO merchant_ton_refund_attempt(body_hash,refund_id,sender,seqno,valid_until,sent_nano,budget_nano,jetton_atoms,funding_budget_nano,platform_signature)
 VALUES(?,?,?,?,?,?,?,?,?,?)`, hash, r.Id, r.Sender, p.Seqno, p.ValidUntil, p.SentNano, remaining, p.JettonAtoms, r.FundingCapNano, sig); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_ton_refund SET state=?,body_hash=? WHERE id=?", TONRefundPaying, hash, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return s.FindTONRefund(ctx, idx)
}

func tonRefundPlan(a model.MerchantTonRefundAttempt) chainassets.TONMerchantReturn {
	return chainassets.TONMerchantReturn{FullUSDTRefund: a.JettonAtoms > 0, JettonAtoms: a.JettonAtoms, Seqno: uint32(a.Seqno), ValidUntil: uint32(a.ValidUntil), SentNano: a.SentNano}
}

func tonRefundRequest(r model.MerchantTonRefund, a model.MerchantTonRefundAttempt) chainreceipt.TONSentRequest {
	return chainreceipt.TONSentRequest{Sender: r.Sender, Recipient: r.Recipient, Atoms: strconv.FormatInt(a.SentNano, 10), BodyHash: a.BodyHash}
}

// Rebuild the original signed wire for each recovery. Even after expiration a
// missing trace cannot authorize another signature, settlement, or release.
func (s *TONPayouts) AdvanceTONRefund(ctx context.Context, node TONRefundNode, idx, hash string, broadcast bool) (model.MerchantTonRefund, error) {
	r, err := s.FindTONRefund(ctx, idx)
	if err != nil {
		return r, err
	}
	if hash == "" || hash != r.BodyHash {
		return r, chainreceipt.ErrConflict
	}
	if r.State != TONRefundPaying {
		return r, nil
	}
	a, err := model.NewMerchantTonRefundAttemptModel(s.store.conn).FindOne(ctx, hash)
	if err != nil {
		return r, err
	}
	if a.RefundId != r.Id || a.Sender != r.Sender || !validTONRefundPlan(r, tonRefundPlan(*a)) || a.FundingBudgetNano != r.FundingCapNano || a.BudgetNano != r.FeeCapNano-r.MerchantNano {
		return r, chainreceipt.ErrConflict
	}
	source, err := s.tonRefundSource(ctx, r)
	if err != nil {
		return r, err
	}
	q, p := source.Snapshot, tonRefundPlan(*a)
	_, signed, wire, err := p.Signed(q, nil, a.PlatformSignature)
	if err != nil || signed != hash {
		return r, chainreceipt.ErrConflict
	}
	var proof chainassets.TONEvidence
	if p.FullUSDTRefund {
		proof, err = node.ReadTONJettonWithdrawalEvidence(ctx, hash, r.Recipient)
	} else {
		proof, err = node.ReadTONSendEvidence(ctx, chainassets.TONTestnet, hash)
	}
	if err != nil {
		return r, err
	}
	costs, err := verifyTONRefundAttempt(ctx, node, r, *a, q, &proof)
	var failed *chainreceipt.TONMerchantReturnNotSent
	switch {
	case errors.Is(err, chainreceipt.ErrTONDispatchAbsent) && broadcast && time.Now().Unix() < a.ValidUntil:
		checked, e := preflightTONRefund(ctx, node, q, r, &p)
		if e != nil {
			return r, e
		}
		if checked != p || time.Now().Unix() >= a.ValidUntil {
			return r, chainreceipt.ErrConflict
		}
		if !a.BroadcastAt.Valid {
			res, e := s.store.conn.ExecCtx(ctx, `UPDATE merchant_ton_refund_attempt SET broadcast_at=UTC_TIMESTAMP(6)
 WHERE body_hash=? AND broadcast_at IS NULL AND sender_tx IS NULL AND valid_until>UNIX_TIMESTAMP()`, hash)
			if e != nil {
				return r, e
			}
			n, e := res.RowsAffected()
			if e != nil || n != 1 {
				return r, chainreceipt.ErrConflict
			}
		}
		return r, node.SubmitTON(ctx, chainassets.TONTestnet, wire)
	case errors.As(err, &failed):
		err = s.recordTONRefundFailure(ctx, r, proof, failed)
	case err == nil:
		err = s.settleTONRefund(ctx, r, costs)
	}
	if err != nil {
		return r, err
	}
	return s.FindTONRefund(ctx, idx)
}

type tonRefundCosts struct {
	senderTx, recipientTx, storage string
	network                        int64
	recipientFee, gain, funded     sql.NullInt64
}

// Failure review passes a nil node: only the stored evidence may be used.
func verifyTONRefundAttempt(ctx context.Context, node TONRefundNode, r model.MerchantTonRefund, a model.MerchantTonRefundAttempt, q chainassets.DepositPreview, proof *chainassets.TONEvidence) (tonRefundCosts, error) {
	var zero tonRefundCosts
	p := tonRefundPlan(a)
	if !validTONRefundPlan(r, p) || a.FundingBudgetNano != r.FundingCapNano || a.BudgetNano != r.FeeCapNano-r.MerchantNano {
		return zero, chainreceipt.ErrConflict
	}
	if p.FullUSDTRefund {
		c, err := chainreceipt.VerifyTONMerchantJettonReturn(ctx, node, q, p, a.BodyHash, proof)
		if err != nil {
			return zero, err
		}
		network, e1 := strconv.ParseInt(c.NetworkNano, 10, 64)
		funding, e2 := strconv.ParseInt(c.FundingNano, 10, 64)
		if e1 != nil || e2 != nil || network < 0 || funding < 0 || c.Atoms != strconv.FormatInt(r.PrincipalUsdtAtoms, 10) || c.BodyHash != r.BodyHash {
			return zero, chainreceipt.ErrConflict
		}
		return tonRefundCosts{senderTx: c.SenderTx, recipientTx: c.RecipientTx, storage: c.PlatformStorageNano, network: network, funded: sql.NullInt64{Int64: funding, Valid: true}}, nil
	}
	c, err := chainreceipt.VerifyTONMerchantReturnAttempt(tonRefundRequest(r, a), *proof, q, p)
	if err != nil {
		return zero, err
	}
	gain, e1 := strconv.ParseInt(c.RecipientGainNano, 10, 64)
	recipientFee, e2 := strconv.ParseInt(c.RecipientFeeNano, 10, 64)
	network := decimal.RequireFromString(c.ChargeableNano).Add(decimal.NewFromInt(recipientFee))
	if e1 != nil || e2 != nil || gain < r.PrincipalNano || !network.BigInt().IsInt64() || network.IsNegative() {
		return zero, chainreceipt.ErrConflict
	}
	return tonRefundCosts{senderTx: c.SenderTx, recipientTx: c.RecipientTx, storage: c.StorageNano, network: network.IntPart(),
		recipientFee: sql.NullInt64{Int64: recipientFee, Valid: true}, gain: sql.NullInt64{Int64: gain, Valid: true}}, nil
}

func (s *TONPayouts) settleTONRefund(ctx context.Context, r model.MerchantTonRefund, c tonRefundCosts) error {
	return s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		// As in balance payments, lock the payer account before merchant_payable.
		// The conditional debit below verifies the full hold in this transaction.
		order, source, err := s.lockTONRefundSource(ctx, s.store.session(tx), r)
		if err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, `UPDATE merchant_ton_refund_attempt SET sender_tx=?,network_nano=?,storage_nano=?,recipient_fee_nano=?,gain_nano=?,funding_nano=?,fee_bearer=? WHERE body_hash=?`,
			c.senderTx, c.network, c.storage, c.recipientFee, c.gain, c.funded, TONFeeMerchant, r.BodyHash); err != nil {
			return err
		}
		used := r.MerchantNano + min(c.network, r.FeeCapNano-r.MerchantNano)
		funding := min(c.funded.Int64, r.FundingCapNano)
		charged := tonRefundFeeUSD(used, funding, decimal.RequireFromString(r.UsdPerTon))
		chainDebit := r.PrincipalUsd.Add(charged)
		total, hold := r.BalanceUsd.Add(chainDebit), tonRefundHold(r)
		entries := []account.Entry{{System: account.SystemMerchantPayable, Side: account.SideDebit, Amount: total}, {System: account.SystemUSDClearing, Side: account.SideCredit, Amount: chainDebit}}
		if r.CombinedTonId.Valid {
			entries = append(entries, account.Credit(source.PayerID, am.KindUSD, r.BalanceUsd))
		}
		voucher, err := s.accounts.Post(ctx, tx, account.Posting{Source: account.Source{Type: account.BusinessMerchantTONRefund, ID: r.Id, Action: account.ActionPost}, OriginalVoucherID: source.VoucherID,
			Entries: entries})
		if err != nil {
			return err
		}
		if err = combinedOneRow(tx.ExecCtx(ctx, `UPDATE merchant_payable SET balance_usd=balance_usd-?,refund_held_usd=refund_held_usd-?
 WHERE merchant_id=? AND refund_held_usd>=? AND balance_usd>=?`, total, hold, order.MerchantId, hold, total)); err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, `UPDATE merchant_ton_refund SET state=?,receive_hash=?,merchant_nano=?,funding_nano=?,charged_fee_usd=?,voucher_id=?,returned_at=UTC_TIMESTAMP(6) WHERE id=?`, RefundCompleted, c.recipientTx, used, funding, charged, voucher, r.Id); err != nil {
			return err
		}
		payment := event.MerchantPayment{MerchantID: order.MerchantId, PayerID: source.PayerID, VoucherID: voucher, AmountUSD: order.AmountUsd.StringFixed(2)}
		notice := event.TONRefund{MerchantPayment: payment, RefundID: r.Id, Hash: c.recipientTx, DebitUSD: total.StringFixed(2), FeeUSD: charged.StringFixed(2)}
		if r.PrincipalUsdtAtoms > 0 {
			notice.PrincipalUSDT = source.Principal.String()
			notice.FundingTON = decimal.New(funding, -9).String()
		} else {
			notice.PrincipalTON = source.Principal.String()
		}
		if r.CombinedTonId.Valid {
			notice.BalanceUSD = r.BalanceUsd.StringFixed(2)
		}
		return event.AppendMerchantTONRefund(ctx, tx, order.Id, notice)
	})
}

func (s *TONPayouts) recordTONRefundFailure(ctx context.Context, r model.MerchantTonRefund, proof chainassets.TONEvidence, f *chainreceipt.TONMerchantReturnNotSent) error {
	data, err := json.Marshal(proof)
	if err != nil {
		return err
	}
	return s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if _, _, e := s.lockTONRefund(ctx, s.store.session(tx), r); e != nil {
			return e
		}
		if _, e := tx.ExecCtx(ctx, `UPDATE merchant_ton_refund_attempt SET sender_tx=?,network_nano=?,storage_nano=?,failure_json=? WHERE body_hash=?`, f.SenderTx, f.FeeNano-f.StorageNano, f.StorageNano, data, r.BodyHash); e != nil {
			return e
		}
		_, e := tx.ExecCtx(ctx, "UPDATE merchant_ton_refund SET state=? WHERE id=?", TONRefundFeeReview, r.Id)
		return e
	})
}

type TONRefundDecision struct{ Bearer, Operator, Reason string }

func (s *TONPayouts) AssessTONRefund(ctx context.Context, idx, hash string, d TONRefundDecision) (model.MerchantTonRefund, error) {
	r, err := s.FindTONRefund(ctx, idx)
	if err != nil {
		return r, err
	}
	d.Operator, d.Reason = strings.TrimSpace(d.Operator), strings.TrimSpace(d.Reason)
	if hash == "" || r.BodyHash != hash || d.Operator == "" || utf8.RuneCountInString(d.Operator) > 96 || !reasonOK(d.Reason) || (d.Bearer != TONFeeMerchant && d.Bearer != TONFeePlatform) {
		return r, chainreceipt.ErrConflict
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		_, source, e := s.lockTONRefund(ctx, s.store.session(tx), r)
		if e != nil {
			return e
		}
		var a model.MerchantTonRefundAttempt
		if e = tx.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_ton_refund_attempt WHERE body_hash=? AND refund_id=? FOR UPDATE", hash, r.Id); e != nil {
			return e
		}
		if a.DecidedAt.Valid && a.FeeBearer == d.Bearer && a.OperatorName == d.Operator && a.DecisionReason == d.Reason {
			return nil
		}
		if r.State != TONRefundFeeReview || !a.FailureJson.Valid || a.DecidedAt.Valid {
			return chainreceipt.ErrConflict
		}
		var proof chainassets.TONEvidence
		if e = json.Unmarshal([]byte(a.FailureJson.String), &proof); e != nil {
			return e
		}
		plan := tonRefundPlan(a)
		_, signed, _, e := plan.Signed(source.Snapshot, nil, a.PlatformSignature)
		if e != nil || signed != hash {
			return chainreceipt.ErrConflict
		}
		_, e = verifyTONRefundAttempt(ctx, nil, r, a, source.Snapshot, &proof)
		var f *chainreceipt.TONMerchantReturnNotSent
		if !errors.As(e, &f) || f.SenderTx != a.SenderTx.String || f.FeeNano-f.StorageNano != a.NetworkNano.Int64 || f.PlatformShortfall && d.Bearer != TONFeePlatform {
			return chainreceipt.ErrConflict
		}
		used := r.MerchantNano
		if d.Bearer == TONFeeMerchant {
			used += min(a.NetworkNano.Int64, r.FeeCapNano-used)
		}
		next := TONRefundRetryReady
		if used == r.FeeCapNano {
			next = TONRefundExhausted
		}
		if _, e = tx.ExecCtx(ctx, "UPDATE merchant_ton_refund_attempt SET fee_bearer=?,operator_name=?,decision_reason=?,decided_at=UTC_TIMESTAMP(6) WHERE body_hash=?", d.Bearer, d.Operator, d.Reason, hash); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_ton_refund SET state=?,merchant_nano=? WHERE id=?", next, used, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return s.FindTONRefund(ctx, idx)
}
