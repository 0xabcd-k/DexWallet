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
	CheckMerchantTONRefund(context.Context, chainassets.DepositPreview, int64, *chainassets.TONMerchantReturn) (chainassets.TONMerchantReturn, error)
	ReadTONSendEvidence(context.Context, string, string) (chainassets.TONEvidence, error)
	SubmitTON(context.Context, string, []byte) error
}

// The isolated Testnet signer pins the wallet, recipient, sequence and spending
// limits independently of the merchant's consent. Recovery never needs its key.
type TONRefundLimit struct {
	Sender, Recipient         string
	PrincipalNano, MaxFeeNano int64
	Seqno                     uint32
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
func (s *TONPayouts) lockTONRefund(ctx context.Context, m *store, r model.MerchantTonRefund) (model.MerchantOrder, deposit.MerchantTONRefundSource, error) {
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
		current.FeeCapNano != r.FeeCapNano || current.UsdPerTon != r.UsdPerTon || current.PaymentHash != r.PaymentHash ||
		current.PrincipalNano != r.PrincipalNano || current.Sender != r.Sender || current.Recipient != r.Recipient || !current.PrincipalUsd.Equal(r.PrincipalUsd) || !current.FeeCapUsd.Equal(r.FeeCapUsd) {
		return order, source, chainreceipt.ErrConflict
	}
	source, err = m.verifyTONSource(ctx, s.order, order, current)
	if err != nil {
		return order, source, err
	}
	var held bool
	if err = m.conn.QueryRowCtx(ctx, &held, "SELECT refund_held_usd>=? FROM merchant_payable WHERE merchant_id=? FOR UPDATE", tonRefundHold(current), order.MerchantId); err != nil {
		return order, source, err
	}
	if !held {
		return order, source, errors.New("missing TON refund reservation")
	}
	return order, source, nil
}

func (s *TONPayouts) SignTONRefund(ctx context.Context, node TONRefundNode, idx, previous string, key ed25519.PrivateKey, limit TONRefundLimit) (model.MerchantTonRefund, error) {
	r, err := s.FindTONRefund(ctx, idx)
	if err != nil {
		return r, err
	}
	remaining := r.FeeCapNano - r.MerchantNano
	if r.BodyHash != previous || (previous == "" && r.State != TONRefundApproved) || (previous != "" && r.State != TONRefundRetryReady) ||
		limit.Sender != r.Sender || limit.Recipient != r.Recipient || limit.PrincipalNano != r.PrincipalNano || remaining <= 0 || remaining > limit.MaxFeeNano {
		return r, chainreceipt.ErrConflict
	}
	source, err := s.tonRefundSource(ctx, r)
	if err != nil {
		return r, err
	}
	p, err := node.CheckMerchantTONRefund(ctx, source.Snapshot, remaining, nil)
	if err != nil {
		return r, err
	}
	if p.Seqno != limit.Seqno || p.JettonAtoms != 0 || p.SentNano < r.PrincipalNano || p.SentNano-r.PrincipalNano > remaining {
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
		if _, e = tx.ExecCtx(ctx, `INSERT INTO merchant_ton_refund_attempt(body_hash,refund_id,sender,seqno,valid_until,sent_nano,budget_nano,platform_signature)
 VALUES(?,?,?,?,?,?,?,?)`, hash, r.Id, r.Sender, p.Seqno, p.ValidUntil, p.SentNano, remaining, sig); e != nil {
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
	return chainassets.TONMerchantReturn{Seqno: uint32(a.Seqno), ValidUntil: uint32(a.ValidUntil), SentNano: a.SentNano}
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
	if a.RefundId != r.Id || a.Sender != r.Sender || a.SentNano < r.PrincipalNano || a.BudgetNano != r.FeeCapNano-r.MerchantNano {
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
	proof, err := node.ReadTONSendEvidence(ctx, chainassets.TONTestnet, hash)
	if err != nil {
		return r, err
	}
	costs, err := chainreceipt.VerifyTONMerchantReturnAttempt(tonRefundRequest(r, *a), proof, q, p)
	var failed *chainreceipt.TONMerchantReturnNotSent
	switch {
	case errors.Is(err, chainreceipt.ErrTONDispatchAbsent) && broadcast && time.Now().Unix() < a.ValidUntil:
		checked, e := node.CheckMerchantTONRefund(ctx, q, a.BudgetNano, &p)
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

func (s *TONPayouts) settleTONRefund(ctx context.Context, r model.MerchantTonRefund, c chainreceipt.TONNativeWithdrawalCost) error {
	gain := decimal.RequireFromString(c.RecipientGainNano)
	// Sender's historical storage and any overdelivery are never billed.
	network := decimal.RequireFromString(c.ChargeableNano).Add(decimal.RequireFromString(c.RecipientFeeNano))
	if !gain.BigInt().IsInt64() || gain.IntPart() < r.PrincipalNano || !network.BigInt().IsInt64() || network.IsNegative() {
		return chainreceipt.ErrConflict
	}
	return s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		order, source, err := s.lockTONRefund(ctx, s.store.session(tx), r)
		if err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, `UPDATE merchant_ton_refund_attempt SET sender_tx=?,network_nano=?,storage_nano=?,recipient_fee_nano=?,gain_nano=?,fee_bearer=? WHERE body_hash=?`,
			c.SenderTx, network.IntPart(), c.StorageNano, c.RecipientFeeNano, c.RecipientGainNano, TONFeeMerchant, r.BodyHash); err != nil {
			return err
		}
		used := r.MerchantNano + min(network.IntPart(), r.FeeCapNano-r.MerchantNano)
		charged := tonFeeUSD(used, decimal.RequireFromString(r.UsdPerTon))
		total, hold := r.PrincipalUsd.Add(charged), tonRefundHold(r)
		voucher, err := s.accounts.Post(ctx, tx, account.Posting{Source: account.Source{Type: account.BusinessMerchantTONRefund, ID: r.Id, Action: account.ActionPost}, OriginalVoucherID: source.VoucherID,
			Entries: []account.Entry{{System: account.SystemMerchantPayable, Side: account.SideDebit, Amount: total}, {System: account.SystemUSDClearing, Side: account.SideCredit, Amount: total}}})
		if err != nil {
			return err
		}
		if err = combinedOneRow(tx.ExecCtx(ctx, `UPDATE merchant_payable SET balance_usd=balance_usd-?,refund_held_usd=refund_held_usd-?
 WHERE merchant_id=? AND refund_held_usd>=? AND balance_usd>=?`, total, hold, order.MerchantId, hold, total)); err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, `UPDATE merchant_ton_refund SET state=?,receive_hash=?,merchant_nano=?,charged_fee_usd=?,voucher_id=?,returned_at=UTC_TIMESTAMP(6) WHERE id=?`, RefundCompleted, c.RecipientTx, used, charged, voucher, r.Id); err != nil {
			return err
		}
		payment := event.MerchantPayment{MerchantID: order.MerchantId, PayerID: source.PayerID, VoucherID: voucher, AmountUSD: order.AmountUsd.StringFixed(2)}
		return event.AppendMerchantTONRefund(ctx, tx, order.Id, event.TONRefund{MerchantPayment: payment, RefundID: r.Id, Hash: c.RecipientTx, PrincipalTON: source.Principal.String(), DebitUSD: total.StringFixed(2), FeeUSD: charged.StringFixed(2)})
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
		_, e = chainreceipt.VerifyTONMerchantReturnAttempt(tonRefundRequest(r, a), proof, source.Snapshot, plan)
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
