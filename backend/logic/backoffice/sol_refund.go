package backoffice

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	SolRefundRealm        Realm = "sol_refund"
	SolRefundQuoted             = "quoted"
	SolRefundApproved           = "approved"
	actionApplySolRefund        = "apply_sol_refund"
	actionReviewSolRefund       = "review_sol_refund"
)

type MerchantSolRefundPreview struct {
	QuoteIdx, PrincipalUSD                                           string
	OrderIdx, PaymentIdx, OrderNo, AmountUSD, WalletHint             string
	PaidSOL, PrincipalSOL, OriginalGasSOL, OriginalUSDPerSOL         string
	RefundUSDPerSOL, PrincipalValueUSD, NetworkFeeSOL, NetworkFeeUSD string
	FeeCapUSD, EstimatedDebitUSD, AvailableUSD, ShortfallUSD         string
	ExpiresAt                                                        int64
}

func (s *Service) CanPreviewMerchantSolRefund(ctx context.Context, chain *chainassets.Service, order model.MerchantOrder) (bool, error) {
	if !s.RefundsEnabled() || !chain.SupportsMerchantSol(chainassets.SolanaDevnetSOL) || order.State != OrderPaid || !order.SolQuoteIdx.Valid || order.CombinedAttemptId.Valid {
		return false, nil
	}
	var ok bool
	err := s.store.conn.QueryRowCtx(ctx, &ok, "SELECT EXISTS(SELECT 1 FROM sol_deposit_order WHERE quote_idx=? AND asset_id=? AND execution_state=? AND credit_voucher_id IS NOT NULL)", order.SolQuoteIdx.String, chainassets.SolanaDevnetSOL, deposit.SolFinalized)
	return ok, err
}

func (s *Service) PreviewMerchantSolRefund(ctx context.Context, chain *chainassets.Service, no string) (MerchantSolRefundPreview, error) {
	var empty MerchantSolRefundPreview
	if !s.RefundsEnabled() || !chain.SupportsMerchantSol(chainassets.SolanaDevnetSOL) {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if !orderNumber.MatchString(no) {
		return empty, apperror.New(apperror.InvalidArgument, nil)
	}
	p, a, err := s.orderOwner(ctx, s.store, false)
	if err != nil {
		return empty, err
	}
	if a.Realm != Merchant || (p.State != Active && p.State != Paused) {
		return empty, apperror.New(apperror.PermissionDenied, nil)
	}
	order, err := s.store.order(ctx, p.MerchantID, no)
	if err != nil {
		return empty, err
	}
	last, err := s.LatestSolRefund(ctx, order.Id)
	if err != nil {
		return empty, err
	}
	if last.Id != 0 && last.State != RefundRejected {
		return empty, apperror.New(apperror.Conflict, nil)
	}
	orderIdx, err := s.Idx(OrderRealm, order.Id)
	if err != nil {
		return empty, err
	}
	paymentIdx, err := s.Idx(PaymentRealm, order.Id)
	if err != nil {
		return empty, err
	}
	source, err := deposit.ReadMerchantSOLRefundSource(ctx, s.store.conn, order, orderIdx)
	if err != nil {
		return empty, err
	}
	q, o := source.Snapshot, source.Receipt
	payment, quote, err := chain.QuoteMerchantSOLRefund(ctx, p.MerchantID, q, o.UserSignature, o.TxSignature.String, o.FinalizedSlot)
	if err != nil {
		return empty, err
	}
	if payment.Terms.FeeLamports != o.ActualLamportsFee || order.PaidFeeUsd != payment.ChargedFeeUSD.String() {
		return empty, apperror.New(apperror.Conflict, errors.New("merchant SOL fee differs from credited receipt"))
	}
	var funds struct {
		Available decimal.Decimal `db:"available"`
	}
	if err = s.store.conn.QueryRowCtx(ctx, &funds, "SELECT balance_usd-refund_held_usd AS available FROM merchant_payable WHERE merchant_id=?", p.MerchantID); err != nil {
		return empty, err
	}
	if !time.Now().Before(quote.Expires) {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("expired merchant refund preview"))
	}
	// The exact asset values are kept separate from the candidate USD debits.
	principal := payment.Principal.Mul(quote.Rate)
	gas := decimal.New(quote.Fee, -9)
	total := principal.Truncate(2).Add(quote.USD)
	shortfall := decimal.Max(decimal.Zero, total.Sub(funds.Available))
	wallet := q.WalletAddress
	var quoteIdx string
	if shortfall.IsZero() && principal.Truncate(2).IsPositive() {
		res, e := s.store.conn.ExecCtx(ctx, `INSERT INTO merchant_sol_refund
 (order_id,previous_id,state,payment_signature,sender,recipient,principal_lamports,fee_cap_lamports,usd_per_sol,principal_usd,fee_cap_usd,expires_at)
 VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, order.Id, last.Id, SolRefundQuoted, o.TxSignature.String, q.FeePayer, wallet, payment.Principal.Shift(9).IntPart(), quote.Fee, quote.Rate.String(), principal.Truncate(2), quote.USD, quote.Expires.UTC().Truncate(time.Millisecond))
		if e != nil {
			return empty, e
		}
		id, e := res.LastInsertId()
		if e != nil {
			return empty, e
		}
		quoteIdx, err = s.Idx(SolRefundRealm, id)
		if err != nil {
			return empty, err
		}
	}
	return MerchantSolRefundPreview{
		QuoteIdx: quoteIdx, PrincipalUSD: principal.Truncate(2).StringFixed(2),
		OrderIdx: orderIdx, PaymentIdx: paymentIdx, OrderNo: order.OrderNo, AmountUSD: order.AmountUsd.StringFixed(2),
		WalletHint: wallet[:5] + "…" + wallet[len(wallet)-5:],
		PaidSOL:    q.PayQuantity, PrincipalSOL: payment.Principal.String(), OriginalGasSOL: payment.FeeQuantity.String(), OriginalUSDPerSOL: q.USDPerCoin,
		RefundUSDPerSOL: quote.Rate.String(), PrincipalValueUSD: principal.String(), NetworkFeeSOL: gas.String(), NetworkFeeUSD: gas.Mul(quote.Rate).String(),
		FeeCapUSD: quote.USD.StringFixed(2), EstimatedDebitUSD: total.StringFixed(2), AvailableUSD: funds.Available.StringFixed(2), ShortfallUSD: shortfall.StringFixed(2), ExpiresAt: quote.Expires.UnixMilli(),
	}, nil
}

type ApplySolRefund struct {
	OrderNo, QuoteIdx, PaymentIdx, PrincipalSOL, PrincipalUSD, FeeCapSOL, FeeCapUSD, RefundUSDPerSOL, Reason string
}

type ReviewSolRefund struct {
	RefundIdx, PaymentIdx, ExpectedState, Decision, Reason string
}

func (m *store) lastSolRefund(ctx context.Context, orderID int64, lock bool) (r model.MerchantSolRefund, err error) {
	q := "SELECT * FROM merchant_sol_refund WHERE order_id=? AND state<>? ORDER BY id DESC LIMIT 1"
	if lock {
		q += " FOR UPDATE"
	}
	err = m.conn.QueryRowCtx(ctx, &r, q, orderID, SolRefundQuoted)
	if errors.Is(err, sqlx.ErrNotFound) {
		err = nil
	}
	return
}

func (s *Service) LatestSolRefund(ctx context.Context, orderID int64) (model.MerchantSolRefund, error) {
	return s.store.lastSolRefund(ctx, orderID, false)
}

func (m *store) lockSolOrder(ctx context.Context, orderID int64) (order model.MerchantOrder, err error) {
	err = m.conn.QueryRowCtx(ctx, &order, orderSelect+" WHERE id=? FOR UPDATE", orderID)
	if errors.Is(err, sqlx.ErrNotFound) {
		err = apperror.New(apperror.NotFound, nil)
	}
	return
}

// Recheck the stored receipt inside the order lock. No remote calls are made
// while funds are locked. A rejection can always free an unsigned reservation.
func (s *Service) verifySolRefund(ctx context.Context, m *store, order model.MerchantOrder, r model.MerchantSolRefund) error {
	_, err := m.verifySolSource(ctx, s.codecs[OrderRealm], order, r)
	return err
}

func (m *store) verifySolSource(ctx context.Context, codec *idcodec.Codec, order model.MerchantOrder, r model.MerchantSolRefund) (int64, error) {
	idx, err := codec.Encode(order.Id)
	if err != nil {
		return 0, err
	}
	source, err := deposit.ReadMerchantSOLRefundSource(ctx, m.conn, order, idx)
	if err != nil {
		return 0, err
	}
	q, o := source.Snapshot, source.Receipt
	p, _, err := q.SignedMerchantSOLSource(o.UserSignature, o.TxSignature.String)
	if err != nil {
		return 0, apperror.New(apperror.Conflict, err)
	}
	rate, err := decimal.NewFromString(r.UsdPerSol)
	if err != nil || !rate.IsPositive() || r.Sender != q.FeePayer || r.Recipient != q.WalletAddress || r.PaymentSignature != o.TxSignature.String ||
		p.Terms.FeeLamports != o.ActualLamportsFee || order.PaidFeeUsd != p.ChargedFeeUSD.String() ||
		!decimal.New(r.PrincipalLamports, -9).Equal(p.Principal) || !p.Principal.Mul(rate).Truncate(2).Equal(r.PrincipalUsd) ||
		!decimal.New(r.FeeCapLamports, -9).Mul(rate).Truncate(2).Equal(r.FeeCapUsd) {
		return 0, apperror.New(apperror.Conflict, errors.New("SOL refund differs from original settlement or authorized quote"))
	}
	return source.Receipt.CreditVoucherId.Int64, nil
}

func (s *Service) ApplySolRefund(ctx context.Context, in ApplySolRefund) (order model.MerchantOrder, err error) {
	if !s.RefundsEnabled() {
		return order, apperror.New(apperror.ServiceUnavailable, nil)
	}
	orderID, err := s.Decode(PaymentRealm, in.PaymentIdx)
	if err != nil || !orderNumber.MatchString(in.OrderNo) || !reasonOK(in.Reason) {
		return order, apperror.New(apperror.InvalidArgument, err)
	}
	id, err := s.Decode(SolRefundRealm, in.QuoteIdx)
	if err != nil {
		return order, apperror.New(apperror.InvalidArgument, err)
	}
	reason := strings.TrimSpace(in.Reason)
	var applicant Actor
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		p, a, e := s.orderOwner(ctx, m, true)
		applicant = a
		if e != nil {
			return e
		}
		if a.Realm != Merchant || p.MerchantID <= 0 || (p.State != Active && p.State != Paused) {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		order, e = m.lockSolOrder(ctx, orderID)
		if e != nil {
			return e
		}
		if order.MerchantId != p.MerchantID || order.OrderNo != in.OrderNo {
			return apperror.New(apperror.NotFound, nil)
		}
		last, e := m.lastSolRefund(ctx, orderID, true)
		if e != nil {
			return e
		}
		var r model.MerchantSolRefund
		e = m.conn.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_sol_refund WHERE id=? AND order_id=? FOR UPDATE", id, orderID)
		if errors.Is(e, sqlx.ErrNotFound) {
			return apperror.New(apperror.NotFound, nil)
		}
		if e != nil {
			return e
		}
		// Application replays attest to the first quote, even after later increases.
		capSOL, capUSD := r.FeeCapLamports, r.FeeCapUsd
		if r.PayoutId.Valid {
			var first model.MerchantSolRefundFee
			e = tx.QueryRowCtx(ctx, &first, "SELECT * FROM merchant_sol_refund_fee WHERE refund_id=? AND authorized_at IS NOT NULL ORDER BY id LIMIT 1 FOR UPDATE", r.Id)
			if e == nil {
				capSOL, capUSD = first.PreviousLamports, first.PreviousUsd
			} else if !errors.Is(e, sqlx.ErrNotFound) {
				return e
			}
		}
		if in.PrincipalSOL != decimal.New(r.PrincipalLamports, -9).String() || in.FeeCapSOL != decimal.New(capSOL, -9).String() ||
			in.PrincipalUSD != r.PrincipalUsd.StringFixed(2) || in.FeeCapUSD != capUSD.StringFixed(2) || in.RefundUSDPerSOL != r.UsdPerSol {
			return apperror.New(apperror.Conflict, nil)
		}
		if last.Id == r.Id && r.Reason == reason {
			return nil
		}
		// Quotes issued before a rejected attempt must not authorize a second refund.
		if r.State != SolRefundQuoted || last.Id != r.PreviousId || last.Id != 0 && last.State != RefundRejected {
			return apperror.New(apperror.Conflict, nil)
		}
		if e = s.verifySolRefund(ctx, m, order, r); e != nil {
			return e
		}
		total := r.PrincipalUsd.Add(r.FeeCapUsd)
		res, e := tx.ExecCtx(ctx, `UPDATE merchant_payable SET refund_held_usd=refund_held_usd+?
 WHERE merchant_id=? AND balance_usd-refund_held_usd>=?`, total, p.MerchantID, total)
		if e != nil {
			return e
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return apperror.New(apperror.InsufficientBalance, nil)
		}
		res, e = tx.ExecCtx(ctx, `UPDATE merchant_sol_refund SET state=?,active_order_id=order_id,reason=?,submitted_at=UTC_TIMESTAMP(6)
 WHERE id=? AND state=? AND expires_at>UTC_TIMESTAMP(6)`, RefundPending, reason, id, SolRefundQuoted)
		if e != nil {
			return e
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return apperror.New(apperror.Conflict, errors.New("expired merchant SOL refund"))
		}
		return s.audit(ctx, m, a, actionApplySolRefund, SolRefundRealm, &Account{Id: id}, r.State, RefundPending, reason, ResultSuccess)
	})
	if err != nil && applicant.Realm == Merchant && applicant.ID > 0 {
		err = s.failure(ctx, applicant, actionApplySolRefund, OrderRealm, &Account{Id: orderID}, reason, err)
	}
	return
}

type SolRefundRecord struct {
	model.MerchantSolRefund
	MerchantID   int64  `db:"merchant_id"`
	MerchantName string `db:"merchant_name"`
	OrderNo      string `db:"order_no"`
}

const solRefundSelect = `SELECT r.*,o.merchant_id,o.merchant_name,o.order_no
 FROM merchant_sol_refund r JOIN merchant_order o ON r.order_id=o.id`

func (s *Service) SolRefunds(ctx context.Context, a Actor, page int64) (rows []SolRefundRecord, err error) {
	if page < 1 || page > 1000000 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	if _, err = s.check(ctx, s.store, a, true, false); err != nil {
		return
	}
	err = s.store.conn.QueryRowsCtx(ctx, &rows, solRefundSelect+` WHERE r.state<>? ORDER BY (r.state=?) DESC,r.id DESC LIMIT ? OFFSET ?`, SolRefundQuoted, RefundPending, PageSize, (page-1)*PageSize)
	return
}

func (s *Service) ReviewSolRefund(ctx context.Context, a Actor, in ReviewSolRefund) (row SolRefundRecord, err error) {
	if !s.RefundsEnabled() {
		return row, apperror.New(apperror.ServiceUnavailable, nil)
	}
	id, err := s.Decode(SolRefundRealm, in.RefundIdx)
	if err != nil || !reasonOK(in.Reason) || in.Decision != Approve && in.Decision != RejectRefund ||
		in.ExpectedState != RefundPending && !(in.ExpectedState == SolRefundApproved && in.Decision == RejectRefund) {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	orderID, err := s.Decode(PaymentRealm, in.PaymentIdx)
	if err != nil {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	reason := strings.TrimSpace(in.Reason)
	next := RefundRejected
	if in.Decision == Approve {
		next = SolRefundApproved
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, a, true, true); e != nil {
			return e
		}
		order, e := m.lockSolOrder(ctx, orderID)
		if e != nil {
			return e
		}
		r, e := m.lastSolRefund(ctx, orderID, true)
		if e != nil {
			return e
		}
		if r.Id != id {
			return apperror.New(apperror.Conflict, nil)
		}
		if r.State == next && r.ReviewReason == reason {
			return nil
		}
		if r.State != in.ExpectedState {
			return apperror.New(apperror.Conflict, nil)
		}
		var active any
		total := r.PrincipalUsd.Add(r.FeeCapUsd)
		if next == SolRefundApproved {
			if e = s.verifySolRefund(ctx, m, order, r); e != nil {
				return e
			}
			var held bool
			if e = m.conn.QueryRowCtx(ctx, &held, "SELECT refund_held_usd>=? FROM merchant_payable WHERE merchant_id=? FOR UPDATE", total, order.MerchantId); e != nil {
				return e
			}
			if !held {
				return errors.New("missing merchant SOL refund reservation")
			}
			active = orderID
		} else {
			res, e := tx.ExecCtx(ctx, "UPDATE merchant_payable SET refund_held_usd=refund_held_usd-? WHERE merchant_id=? AND refund_held_usd>=?", total, order.MerchantId, total)
			if e != nil {
				return e
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n != 1 {
				return errors.New("missing merchant SOL refund reservation")
			}
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_refund SET state=?,active_order_id=?,review_reason=?,reviewed_at=UTC_TIMESTAMP(6) WHERE id=?", next, active, reason, id)
		if e != nil {
			return e
		}
		return s.audit(ctx, m, a, actionReviewSolRefund, SolRefundRealm, &Account{Id: id}, r.State, next, reason, ResultSuccess)
	})
	if err != nil {
		return row, s.failure(ctx, a, actionReviewSolRefund, SolRefundRealm, &Account{Id: id}, reason, err)
	}
	err = s.store.conn.QueryRowCtx(ctx, &row, solRefundSelect+" WHERE r.id=?", id)
	return
}
