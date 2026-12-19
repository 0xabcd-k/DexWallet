package backoffice

import (
	"context"
	"errors"
	"strconv"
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
	BalanceUSD                                                       string
	ExecutionEnabled                                                 bool
	QuoteIdx, PrincipalUSD                                           string
	OrderIdx, PaymentIdx, OrderNo, AmountUSD, WalletHint             string
	PaidSOL, PrincipalSOL, OriginalGasSOL, OriginalUSDPerSOL         string
	RefundUSDPerSOL, PrincipalValueUSD, NetworkFeeSOL, NetworkFeeUSD string
	FeeCapUSD, EstimatedDebitUSD, AvailableUSD, ShortfallUSD         string
	ExpiresAt                                                        int64
}

func (s *Service) MerchantSolanaRefundAsset(ctx context.Context, chain *chainassets.Service, order model.MerchantOrder) (string, error) {
	if !s.RefundsEnabled() || order.State != OrderPaid || !order.SolQuoteIdx.Valid || order.CombinedBaseId.Valid || order.CombinedTonId.Valid {
		return "", nil
	}
	var asset string
	err := s.store.conn.QueryRowCtx(ctx, &asset, "SELECT asset_id FROM sol_deposit_order WHERE quote_idx=? AND execution_state=? AND credit_voucher_id IS NOT NULL", order.SolQuoteIdx.String, deposit.SolFinalized)
	if errors.Is(err, sqlx.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !chain.SupportsMerchantSol(asset) || (order.CombinedAttemptId.Valid && !chainassets.SupportsCombinedSolRefundAsset(asset)) {
		return "", nil
	}
	return asset, nil
}

type solanaRefundEstimate struct {
	order                model.MerchantOrder
	previousID           int64
	orderIdx, paymentIdx string
	source               deposit.MerchantSOLRefundSource
	payment              chainassets.MerchantSolPayment
	quote                chainassets.SolReturnQuote
	available            decimal.Decimal
}

func (s *Service) refundOrder(ctx context.Context, no string) (model.MerchantOrder, error) {
	var empty model.MerchantOrder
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
	return s.store.order(ctx, p.MerchantID, no)
}

func (s *Service) estimateSolanaRefund(ctx context.Context, chain *chainassets.Service, no, asset string) (solanaRefundEstimate, error) {
	var empty solanaRefundEstimate
	if !s.RefundsEnabled() || !chain.SupportsMerchantSol(asset) {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	order, err := s.refundOrder(ctx, no)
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
	source, err := deposit.ReadMerchantSolanaRefundSource(ctx, s.store.conn, order, orderIdx, asset)
	if err != nil {
		return empty, err
	}
	q, o := source.Snapshot, source.Receipt
	var payment chainassets.MerchantSolPayment
	var quote chainassets.SolReturnQuote
	switch asset {
	case chainassets.SolanaDevnetUSDC:
		payment, quote, err = chain.QuoteMerchantUSDCRefund(ctx, order.MerchantId, q, o.UserSignature, o.TxSignature.String, o.FinalizedSlot, o.ActualFundingLamports)
	case chainassets.SolanaDevnetSOL:
		payment, quote, err = chain.QuoteMerchantSOLRefund(ctx, order.MerchantId, q, o.UserSignature, o.TxSignature.String, o.FinalizedSlot)
	default:
		payment, quote, err = chain.QuoteMerchantTestUSDTRefund(ctx, order.MerchantId, q, o.UserSignature, o.TxSignature.String, o.FinalizedSlot, o.ActualFundingLamports)
	}
	if err != nil {
		return empty, err
	}
	if payment.Terms.FeeLamports != o.ActualLamportsFee || order.PaidFeeUsd != payment.ChargedFeeUSD.String() {
		return empty, apperror.New(apperror.Conflict, errors.New("merchant Solana fee differs from credited receipt"))
	}
	var funds struct {
		Available decimal.Decimal `db:"available"`
	}
	if err = s.store.conn.QueryRowCtx(ctx, &funds, "SELECT balance_usd-refund_held_usd AS available FROM merchant_payable WHERE merchant_id=?", order.MerchantId); err != nil {
		return empty, err
	}
	if !time.Now().Before(quote.Expires) {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("expired merchant refund preview"))
	}
	return solanaRefundEstimate{order: order, previousID: last.Id, orderIdx: orderIdx, paymentIdx: paymentIdx, source: source, payment: payment, quote: quote, available: funds.Available}, nil
}

func refundAtoms(r model.MerchantSolRefund) string {
	if r.PrincipalTokenAtoms > 0 {
		return strconv.FormatInt(r.PrincipalTokenAtoms, 10)
	}
	return strconv.FormatInt(r.PrincipalLamports, 10)
}

func refundHold(r model.MerchantSolRefund) decimal.Decimal {
	return r.BalanceUsd.Add(r.PrincipalUsd).Add(r.FeeCapUsd).Add(r.FundingCapUsd)
}

func (s *Service) combinedRefundEnabled(asset string) bool {
	switch asset {
	case chainassets.SolanaDevnetSOL:
		return s.combinedSOLRefunds
	case chainassets.SolanaDevnetUSDC:
		return s.combinedUSDCRefunds
	default:
		return false
	}
}

// Store both rates from one observation. A shortfall never yields an executable quote.
func (s *Service) saveSolanaRefundQuote(ctx context.Context, v solanaRefundEstimate) (idx string, total, short decimal.Decimal, err error) {
	q, quote := v.source.Snapshot, v.quote
	principal := v.payment.Principal.Mul(quote.AssetRate).Truncate(2)
	total = v.source.BalanceUSD.Add(principal).Add(quote.USD).Add(quote.FundingUSD)
	short = decimal.Max(decimal.Zero, total.Sub(v.available))
	if !short.IsZero() || !principal.IsPositive() || (v.order.CombinedAttemptId.Valid && !s.combinedRefundEnabled(q.AssetID)) {
		return
	}
	var native, tokenAtoms int64
	var tokenRate string
	if _, token := chainassets.SolanaTokenMint(q.AssetID); token && (q.AssetID == chainassets.SolanaDevnetUSDC || s.testUSDTRefunds) {
		atoms := v.payment.Principal.Shift(6)
		if !atoms.BigInt().IsInt64() {
			return "", total, short, apperror.New(apperror.Conflict, errors.New("token refund exceeds supported amount"))
		}
		tokenAtoms, tokenRate = atoms.IntPart(), quote.AssetRate.String()
	} else if q.AssetID == chainassets.SolanaDevnetSOL {
		native = v.payment.Principal.Shift(9).IntPart()
	} else {
		return "", total, short, apperror.New(apperror.Conflict, errors.New("Solana refund is estimate-only for this asset"))
	}
	res, err := s.store.conn.ExecCtx(ctx, `INSERT INTO merchant_sol_refund
 (order_id,combined_attempt_id,balance_usd,previous_id,state,payment_signature,sender,recipient,asset_id,principal_lamports,principal_token_atoms,fee_cap_lamports,usd_per_sol,usd_per_token,principal_usd,fee_cap_usd,funding_cap_lamports,funding_cap_usd,expires_at)
 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, v.order.Id, v.order.CombinedAttemptId, v.source.BalanceUSD, v.previousID, SolRefundQuoted, v.source.Receipt.TxSignature.String, q.FeePayer, q.WalletAddress, q.AssetID, native, tokenAtoms, quote.Fee, quote.Rate.String(), tokenRate, principal, quote.USD, quote.Funding, quote.FundingUSD, quote.Expires.UTC().Truncate(time.Millisecond))
	if err != nil {
		return
	}
	id, err := res.LastInsertId()
	if err != nil {
		return
	}
	idx, err = s.Idx(SolRefundRealm, id)
	return
}

func (s *Service) PreviewMerchantSolRefund(ctx context.Context, chain *chainassets.Service, no string) (MerchantSolRefundPreview, error) {
	var empty MerchantSolRefundPreview
	v, err := s.estimateSolanaRefund(ctx, chain, no, chainassets.SolanaDevnetSOL)
	if err != nil {
		return empty, err
	}
	order, payment, quote := v.order, v.payment, v.quote
	q := v.source.Snapshot
	// The exact asset values are kept separate from the candidate USD debits.
	principal := payment.Principal.Mul(quote.Rate)
	gas := decimal.New(quote.Fee, -9)
	quoteIdx, total, shortfall, err := s.saveSolanaRefundQuote(ctx, v)
	if err != nil {
		return empty, err
	}
	wallet := q.WalletAddress
	return MerchantSolRefundPreview{
		BalanceUSD: q.CombinedBalanceUSD, ExecutionEnabled: !order.CombinedAttemptId.Valid || s.combinedRefundEnabled(q.AssetID),
		QuoteIdx: quoteIdx, PrincipalUSD: principal.Truncate(2).StringFixed(2),
		OrderIdx: v.orderIdx, PaymentIdx: v.paymentIdx, OrderNo: order.OrderNo, AmountUSD: order.AmountUsd.StringFixed(2),
		WalletHint: wallet[:5] + "…" + wallet[len(wallet)-5:],
		PaidSOL:    q.PayQuantity, PrincipalSOL: payment.Principal.String(), OriginalGasSOL: payment.FeeQuantity.String(), OriginalUSDPerSOL: q.USDPerCoin,
		RefundUSDPerSOL: quote.Rate.String(), PrincipalValueUSD: principal.String(), NetworkFeeSOL: gas.String(), NetworkFeeUSD: gas.Mul(quote.Rate).String(),
		FeeCapUSD: quote.USD.StringFixed(2), EstimatedDebitUSD: total.StringFixed(2), AvailableUSD: v.available.StringFixed(2), ShortfallUSD: shortfall.StringFixed(2), ExpiresAt: quote.Expires.UnixMilli(),
	}, nil
}

type ApplySolRefund struct {
	BalanceUSD                                                                                               string
	TokenAssetID, PrincipalToken, RefundUSDPerToken, FundingCapSOL, FundingCapUSD                            string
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

func (m *store) lockRefundOrder(ctx context.Context, orderID int64) (order model.MerchantOrder, err error) {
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
	source, err := deposit.ReadMerchantSolanaRefundSource(ctx, m.conn, order, idx, r.AssetId)
	if err != nil {
		return 0, err
	}
	q, o := source.Snapshot, source.Receipt
	p, _, err := q.SignedMerchantRefundSource(r.AssetId, o.UserSignature, o.TxSignature.String)
	if err != nil {
		return 0, apperror.New(apperror.Conflict, err)
	}
	rate, err := decimal.NewFromString(r.UsdPerSol)
	principal, principalRate := decimal.New(r.PrincipalLamports, -9), rate
	if r.PrincipalTokenAtoms > 0 {
		principal = decimal.New(r.PrincipalTokenAtoms, -6)
		var e error
		principalRate, e = decimal.NewFromString(r.UsdPerToken)
		if e != nil || !principalRate.IsPositive() {
			return 0, apperror.New(apperror.Conflict, e)
		}
	}
	if r.CombinedAttemptId != order.CombinedAttemptId || !r.BalanceUsd.Equal(source.BalanceUSD) ||
		err != nil || !rate.IsPositive() || r.Sender != q.FeePayer || r.Recipient != q.WalletAddress || r.PaymentSignature != o.TxSignature.String ||
		p.Terms.FeeLamports != o.ActualLamportsFee || order.PaidFeeUsd != p.ChargedFeeUSD.String() ||
		o.ActualFundingLamports > p.Terms.MaxFundingLamports || !principal.Equal(p.Principal) || !p.Principal.Mul(principalRate).Truncate(2).Equal(r.PrincipalUsd) ||
		!decimal.New(r.FundingCapLamports, -9).Mul(rate).Truncate(2).Equal(r.FundingCapUsd) ||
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
		order, e = m.lockRefundOrder(ctx, orderID)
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
		fundingSOL, fundingUSD := r.FundingCapLamports, r.FundingCapUsd
		if r.PayoutId.Valid {
			var first model.MerchantSolRefundFee
			e = tx.QueryRowCtx(ctx, &first, "SELECT * FROM merchant_sol_refund_fee WHERE refund_id=? AND authorized_at IS NOT NULL ORDER BY id LIMIT 1 FOR UPDATE", r.Id)
			if e == nil {
				capSOL, capUSD = first.PreviousLamports, first.PreviousUsd
				fundingSOL, fundingUSD = first.PreviousFunding, first.PreviousFundingUsd
			} else if !errors.Is(e, sqlx.ErrNotFound) {
				return e
			}
		}
		if r.PrincipalTokenAtoms > 0 {
			if in.TokenAssetID != r.AssetId || in.PrincipalSOL != "" || in.PrincipalToken != decimal.New(r.PrincipalTokenAtoms, -6).String() || in.RefundUSDPerToken != r.UsdPerToken ||
				in.FundingCapSOL != decimal.New(fundingSOL, -9).String() || in.FundingCapUSD != fundingUSD.StringFixed(2) {
				return apperror.New(apperror.Conflict, nil)
			}
		} else if in.TokenAssetID != "" || in.PrincipalToken != "" || in.PrincipalSOL != decimal.New(r.PrincipalLamports, -9).String() {
			return apperror.New(apperror.Conflict, nil)
		}
		balance := ""
		if r.CombinedAttemptId.Valid {
			balance = r.BalanceUsd.StringFixed(2)
		}
		if in.BalanceUSD != balance || in.FeeCapSOL != decimal.New(capSOL, -9).String() ||
			in.PrincipalUSD != r.PrincipalUsd.StringFixed(2) || in.FeeCapUSD != capUSD.StringFixed(2) || in.RefundUSDPerSOL != r.UsdPerSol {
			return apperror.New(apperror.Conflict, nil)
		}
		if last.Id == r.Id && r.Reason == reason {
			return nil
		}
		if r.CombinedAttemptId.Valid && !s.combinedRefundEnabled(r.AssetId) {
			return apperror.New(apperror.ServiceUnavailable, nil)
		}
		if r.AssetId != chainassets.SolanaDevnetSOL && r.AssetId != chainassets.SolanaDevnetUSDC && !s.testUSDTRefunds {
			return apperror.New(apperror.ServiceUnavailable, nil)
		}
		// Quotes issued before a rejected attempt must not authorize a second refund.
		if r.State != SolRefundQuoted || last.Id != r.PreviousId || last.Id != 0 && last.State != RefundRejected {
			return apperror.New(apperror.Conflict, nil)
		}
		if e = s.verifySolRefund(ctx, m, order, r); e != nil {
			return e
		}
		total := refundHold(r)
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
		order, e := m.lockRefundOrder(ctx, orderID)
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
		total := refundHold(r)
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
