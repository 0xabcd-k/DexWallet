package backoffice

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/event"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Only Sign accepts a key. Recovery follows the current committed hash.
type BasePayouts struct {
	store         *store
	tx            *transaction.Runner
	accounts      *account.Service
	order, refund *idcodec.Codec
}

func (s *Service) BasePayouts() *BasePayouts {
	return &BasePayouts{s.store, s.tx, s.accounts, s.codecs[OrderRealm], s.codecs[BaseRefundRealm]}
}

func NewSepoliaBasePayouts(db *sql.DB, secret string) (*BasePayouts, error) {
	o, err := idcodec.New(secret, idcodec.MerchantOrder)
	if err != nil {
		return nil, err
	}
	r, err := idcodec.New(secret, idcodec.MerchantBaseRefund)
	if err != nil {
		return nil, err
	}
	conn := sqlx.NewSqlConnFromDB(db)
	return &BasePayouts{&store{conn: conn}, transaction.New(db), account.New(am.NewUserAccountModel(conn)), o, r}, nil
}

func (s *BasePayouts) Find(ctx context.Context, idx string) (r bm.MerchantBaseRefund, err error) {
	id, err := s.refund.Decode(idx)
	if err != nil {
		return r, err
	}
	err = s.store.conn.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_base_refund WHERE id=? AND submitted_at IS NOT NULL", id)
	return
}

func (s *BasePayouts) Sender(chain *chainassets.Service, address string) (*chainsend.Base, error) {
	conn := s.store.conn
	send, err := chainsend.NewBase(conn, address, chain, chainreceipt.NewBase(conn, s.tx, chain))
	if err != nil {
		return nil, err
	}
	return send.WithMerchantRefund(s.Settle), nil
}

func baseRefundSignable(r bm.MerchantBaseRefund, previous string) bool {
	if previous == "" {
		return r.State == BaseRefundApproved && !r.PayoutId.Valid
	}
	return r.State == BaseRefundRetryReady && previous == r.PayoutHash
}

// Simulation runs outside the lock. Approval, amount, original proof and
// remaining allowance are checked again while reserving the sender's nonce.
func (s *BasePayouts) Sign(ctx context.Context, chain *chainassets.Service, idx, previous string, key *ecdsa.PrivateKey, limit *big.Int) (bm.MerchantBaseRefund, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if previous == "" && r.PayoutId.Valid {
		return r, nil
	}
	if !baseRefundSignable(r, previous) || limit == nil || limit.Sign() <= 0 {
		return r, errors.New("approved Base refund and positive operator limit required")
	}
	remaining := r.FeeCapWei.Sub(r.MerchantWei)
	budget := decimal.Min(remaining, decimal.NewFromBigInt(limit, 0))
	env, until, err := chain.MerchantBaseChangeEnvelope(ctx, r.AssetId, r.Sender, r.Recipient, r.PrincipalAtoms.BigInt(), budget.BigInt())
	if err != nil {
		return r, err
	}
	send, err := s.Sender(chain, r.Sender)
	if err != nil {
		return r, err
	}
	req := fmt.Sprintf("%s%d:%d", chainsend.MerchantRefundPrefix, r.Id, r.PayoutId.Int64)
	transfer := chainsend.BaseTransfer{AssetID: r.AssetId, Recipient: r.Recipient, WeiAmount: r.PrincipalAtoms.String()}
	if r.AssetId == baseusdc.AssetID {
		transfer.WeiAmount, transfer.TokenAtoms = "0", r.PrincipalAtoms.String()
	}
	intent := chainsend.BaseWithdrawalSigning{BaseTransfer: transfer, Sender: r.Sender, Nonce: env.Nonce, GasLimit: env.Gas, MaxFeePerGas: decimal.NewFromBigInt(env.GasFeeCap, 0), PriorityFeePerGas: decimal.NewFromBigInt(env.GasTipCap, 0), ExpiresAt: until}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		order, e := m.lockRefundOrder(ctx, r.OrderId)
		if e != nil {
			return e
		}
		current, e := m.lastBaseRefund(ctx, r.OrderId, true)
		if e != nil {
			return e
		}
		if current.Id != r.Id {
			return chainsend.ErrConflict
		}
		if current.PayoutId != r.PayoutId && current.PayoutId.Valid {
			return nil
		}
		if !baseRefundSignable(current, previous) || current.Sender != r.Sender || current.Recipient != r.Recipient || current.AssetId != r.AssetId || !current.PrincipalAtoms.Equal(r.PrincipalAtoms) || budget.GreaterThan(current.FeeCapWei.Sub(current.MerchantWei)) {
			return chainsend.ErrConflict
		}
		if _, e = m.verifyBaseSource(ctx, s.order, order, current); e != nil {
			return e
		}
		var held bool
		if e = tx.QueryRowCtx(ctx, &held, "SELECT refund_held_usd>=? FROM merchant_payable WHERE merchant_id=? FOR UPDATE", baseRefundHold(current), order.MerchantId); e != nil {
			return e
		}
		if !held {
			return errors.New("missing Base refund funds")
		}
		id, hash, e := send.InsertMerchantRefund(ctx, tx, req, intent, key)
		if e != nil {
			return e
		}
		if _, e = tx.ExecCtx(ctx, "INSERT INTO merchant_base_refund_attempt(payout_id,refund_id,budget_wei) VALUES(?,?,?)", id, r.Id, budget); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_base_refund SET state=?,payout_id=?,payout_hash=? WHERE id=?", BaseRefundPaying, id, hash, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}

func (s *BasePayouts) Advance(ctx context.Context, chain *chainassets.Service, idx, hash string) (bm.MerchantBaseRefund, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if hash == "" || r.PayoutHash != hash {
		return r, chainsend.ErrConflict
	}
	if r.State != BaseRefundPaying {
		return r, nil
	}
	send, err := s.Sender(chain, r.Sender)
	if err != nil {
		return r, err
	}
	p, err := pm.NewBasePayoutModel(s.store.conn).FindOne(ctx, r.PayoutId.Int64)
	if err != nil {
		return r, err
	}
	if p.TxHash != hash || !strings.HasPrefix(p.RequestKey, chainsend.MerchantRefundPrefix) {
		return r, chainsend.ErrConflict
	}
	if _, err = send.Step(ctx, p.RequestKey); err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}

// Verified Base receipts are persisted separately. The terminal payout,
// merchant debit, voucher and notification must commit together.
func (s *BasePayouts) Settle(ctx context.Context, p *pm.BasePayout, stored chainreceipt.Stored, failure *chainreceipt.BasePayoutFailure) error {
	atoms := p.WeiAmount
	if p.AssetId == baseusdc.AssetID {
		atoms = p.TokenAtoms
		if p.WeiAmount != "0" {
			return chainsend.ErrConflict
		}
	}
	var logIndex any
	facts := stored.Receipt.Transaction
	if failure != nil {
		facts = failure.Transaction()
	} else {
		e := stored.Receipt.Event
		if e.SourceOwner != p.Sender || e.RecipientOwner != p.Recipient || e.Atoms != atoms || e.AssetID != p.AssetId {
			return chainsend.ErrConflict
		}
		if p.AssetId == baseusdc.AssetID {
			logIndex = e.Instruction
		}
	}
	cost, ok := new(big.Int).SetString(facts.FeeAtoms, 10)
	if !ok || cost.Sign() < 0 || facts.Network != chainassets.BaseSepolia || facts.Signature != p.TxHash || facts.FeePayer != p.Sender || !chainassets.IsBaseWithdrawalAsset(p.AssetId) {
		return chainsend.ErrConflict
	}
	fee := decimal.NewFromBigInt(cost, 0)
	var orderID int64
	if err := s.store.conn.QueryRowCtx(ctx, &orderID, "SELECT order_id FROM merchant_base_refund WHERE payout_id=?", p.Id); err != nil {
		return err
	}
	return s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		order, err := m.lockRefundOrder(ctx, orderID)
		if err != nil {
			return err
		}
		r, err := m.lastBaseRefund(ctx, orderID, true)
		if err != nil {
			return err
		}
		if r.PayoutId.Int64 != p.Id || r.PayoutHash != p.TxHash || r.Sender != p.Sender || r.Recipient != p.Recipient || r.AssetId != p.AssetId || r.PrincipalAtoms.String() != atoms {
			return chainsend.ErrConflict
		}
		if r.State != BaseRefundPaying {
			return nil
		}
		var a bm.MerchantBaseRefundAttempt
		if err = tx.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_base_refund_attempt WHERE payout_id=? AND refund_id=? FOR UPDATE", p.Id, r.Id); err != nil {
			return err
		}
		state, recovery, bearer := chainsend.BaseConfirmed, chainsend.RecoveryConfirmed, BaseFeeMerchant
		var proof any
		if failure != nil {
			state, recovery, bearer = chainsend.BaseFailed, chainsend.RecoveryFailed, ""
			proof = failure.EvidenceJSON()
		}
		res, err := tx.ExecCtx(ctx, `UPDATE base_payout SET state=?,transfer_log_index=?,recovery_state=?,recovery_lease_until=NULL,recovery_checked_at=UTC_TIMESTAMP(6),recovery_error=''
 WHERE id=? AND tx_hash=? AND state IN (?,?)`, state, logIndex, recovery, p.Id, p.TxHash, chainsend.Signed, chainsend.Submitted)
		if err != nil {
			return err
		}
		if n, e := res.RowsAffected(); e != nil {
			return e
		} else if n != 1 {
			return chainsend.ErrConflict
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE merchant_base_refund_attempt SET actual_wei=?,failure_json=?,fee_bearer=? WHERE payout_id=?", fee, proof, bearer, p.Id); err != nil {
			return err
		}
		if failure != nil {
			_, err = tx.ExecCtx(ctx, "UPDATE merchant_base_refund SET state=? WHERE id=?", BaseRefundFeeReview, r.Id)
			return err
		}
		source, err := m.verifyBaseSource(ctx, s.order, order, r)
		if err != nil {
			return err
		}
		rate, err := decimal.NewFromString(r.UsdPerEth)
		if err != nil {
			return err
		}
		billable := decimal.Min(r.FeeCapWei, r.MerchantWei.Add(fee))
		charged := baseFeeUSD(billable, rate)
		chainDebit := r.PrincipalUsd.Add(charged)
		total, hold := r.BalanceUsd.Add(chainDebit), baseRefundHold(r)
		entries := []account.Entry{{System: account.SystemMerchantPayable, Side: account.SideDebit, Amount: total}, {System: account.SystemUSDClearing, Side: account.SideCredit, Amount: chainDebit}}
		if r.CombinedBaseId.Valid {
			entries = append(entries, account.Credit(source.PayerID, am.KindUSD, r.BalanceUsd))
		}
		voucher, err := s.accounts.Post(ctx, tx, account.Posting{Source: account.Source{Type: account.BusinessMerchantBaseRefund, ID: r.Id, Action: account.ActionPost}, OriginalVoucherID: source.VoucherID,
			Entries: entries})
		if err != nil {
			return err
		}
		res, err = tx.ExecCtx(ctx, `UPDATE merchant_payable SET balance_usd=balance_usd-?,refund_held_usd=refund_held_usd-?
 WHERE merchant_id=? AND refund_held_usd>=? AND balance_usd>=?`, total, hold, order.MerchantId, hold, total)
		if err != nil {
			return err
		}
		if n, e := res.RowsAffected(); e != nil {
			return e
		} else if n != 1 {
			return errors.New("missing Base refund reservation")
		}
		if _, err = tx.ExecCtx(ctx, `UPDATE merchant_base_refund SET state=?,merchant_wei=?,charged_fee_usd=?,voucher_id=?,returned_at=UTC_TIMESTAMP(6) WHERE id=?`, RefundCompleted, billable, charged, voucher, r.Id); err != nil {
			return err
		}
		payment := event.MerchantPayment{MerchantID: order.MerchantId, PayerID: source.PayerID, VoucherID: voucher, AmountUSD: order.AmountUsd.StringFixed(2)}
		eth, usdc := BaseRefundPrincipal(r)
		settlement := event.BaseRefund{MerchantPayment: payment, RefundID: r.Id, Hash: p.TxHash, PrincipalETH: eth, PrincipalUSDC: usdc, DebitUSD: total.StringFixed(2), FeeUSD: charged.StringFixed(2)}
		if r.CombinedBaseId.Valid {
			settlement.BalanceUSD = r.BalanceUsd.StringFixed(2)
		}
		return event.AppendMerchantBaseRefund(ctx, tx, order.Id, settlement)
	})
}

type BaseRefundDecision struct{ Bearer, Operator, Reason string }

func (s *BasePayouts) Assess(ctx context.Context, idx, hash string, d BaseRefundDecision) (bm.MerchantBaseRefund, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	d.Operator, d.Reason = strings.TrimSpace(d.Operator), strings.TrimSpace(d.Reason)
	if hash == "" || r.PayoutHash != hash || d.Operator == "" || utf8.RuneCountInString(d.Operator) > 96 || !reasonOK(d.Reason) || (d.Bearer != BaseFeeMerchant && d.Bearer != BaseFeePlatform) {
		return r, chainsend.ErrConflict
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := m.lockRefundOrder(ctx, r.OrderId); e != nil {
			return e
		}
		current, e := m.lastBaseRefund(ctx, r.OrderId, true)
		if e != nil {
			return e
		}
		if current.Id != r.Id || current.PayoutHash != hash {
			return chainsend.ErrConflict
		}
		var a bm.MerchantBaseRefundAttempt
		if e = tx.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_base_refund_attempt WHERE refund_id=? AND payout_id=? FOR UPDATE", r.Id, r.PayoutId.Int64); e != nil {
			return e
		}
		if !a.FailureJson.Valid || !a.ActualWei.Valid {
			return chainsend.ErrConflict
		}
		if a.FeeBearer == d.Bearer && a.OperatorName == d.Operator && a.DecisionReason == d.Reason {
			return nil
		}
		if current.State != BaseRefundFeeReview || a.FeeBearer != "" {
			return chainsend.ErrConflict
		}
		used := current.MerchantWei
		if d.Bearer == BaseFeeMerchant {
			used = decimal.Min(current.FeeCapWei, used.Add(a.ActualWei.Decimal))
		}
		state := BaseRefundRetryReady
		if used.Equal(current.FeeCapWei) {
			state = BaseRefundExhausted
		}
		if _, e = tx.ExecCtx(ctx, "UPDATE merchant_base_refund_attempt SET fee_bearer=?,operator_name=?,decision_reason=?,decided_at=UTC_TIMESTAMP(6) WHERE payout_id=?", d.Bearer, d.Operator, d.Reason, a.PayoutId); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_base_refund SET state=?,merchant_wei=? WHERE id=?", state, used, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}
