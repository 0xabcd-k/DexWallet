package backoffice

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
	account "github.com/0xabcd-k/DexWallet/backend/model/account"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	TransferEventRealm Realm = "receipt_event"
	actionAssignReview       = "assign_payment_review"
)

// A link targets one attempt or one independent transfer, even if the same
// order later receives another payment.
type ReviewTarget struct{ OrderIdx, QuoteIdx, EventIdx string }

type PaymentReview struct {
	SolCreditState, NetworkFeeSol, ChainUSD string `db:"-"`
	FinalizedSlot                           int64  `db:"-"`

	OrderNo                        string                         `db:"order_no"`
	MerchantName                   string                         `db:"merchant_name"`
	MerchantID                     int64                          `db:"merchant_id"`
	UserID                         int64                          `db:"payer_id"`
	Amount                         decimal.Decimal                `db:"amount_usd"`
	CreatedAt                      time.Time                      `db:"created_at"`
	ExpiresAt                      time.Time                      `db:"expires_at"`
	AsOf                           time.Time                      `db:"as_of"`
	QuoteIdx                       string                         `db:"quote_idx"`
	Snapshot                       string                         `db:"snapshot"`
	Asset                          string                         `db:"asset_id"`
	Balance                        decimal.NullDecimal            `db:"balance_usd"`
	Principal                      decimal.NullDecimal            `db:"principal_held"`
	Failure                        decimal.NullDecimal            `db:"failure_held"`
	Change                         decimal.NullDecimal            `db:"change_held"`
	Funding                        decimal.NullDecimal            `db:"funding_held"`
	ReturnFee                      decimal.NullDecimal            `db:"return_held"`
	Execution                      string                         `db:"execution"`
	Signature                      string                         `db:"signature"`
	ReviewKind                     string                         `db:"review_kind"`
	HistorySource                  int64                          `db:"history_source"`
	ReviewSource                   int64                          `db:"review_source"`
	ReviewAfter                    sql.NullTime                   `db:"review_after"`
	LastValidHeight                int64                          `db:"last_valid_height"`
	CheckedSlot                    int64                          `db:"checked_slot"`
	ReceiptState                   string                         `db:"receipt_state"`
	Responsibility                 string                         `db:"responsibility"`
	Reason                         string                         `db:"reason"`
	ReceiptSignature               string                         `db:"receipt_signature"`
	EventKind                      string                         `db:"event_kind"`
	Position                       int64                          `db:"position"`
	Network                        string                         `db:"network"`
	Slot                           int64                          `db:"slot"`
	ObservedAt                     sql.NullTime                   `db:"observed_at"`
	Sender                         string                         `db:"sender"`
	Receiver                       string                         `db:"receiver"`
	Atoms                          string                         `db:"atoms"`
	Places                         int32                          `db:"places"`
	MerchantIdx, UserIdx, Quantity string                         `db:"-"`
	Terms                          ReviewTerms                    `db:"-"`
	History                        []bm.MerchantSolEvidenceReview `db:"-"`
}

type ReviewTerms struct{ AssetID, PayQuantity, WalletAddress, Recipient string }

// Use the original quote for both legs. A returned or reassigned payment must
// never pick up the order's next quote or its holds.
var paymentReviewSQL = `WITH receipts AS (` + pendingReceipts + `), target AS (
 SELECT o.id order_id,COALESCE(o.sol_quote_idx,sq.quote_idx,o.base_quote_idx,o.ton_quote_idx) quote_idx,
        0 event_id,NULL stage,NULL reason,NULL payer_id
 FROM merchant_order o LEFT JOIN merchant_combined_sol_quote sq ON sq.id=o.combined_attempt_id
 WHERE o.id=? AND o.state=? AND COALESCE(o.sol_quote_idx,sq.quote_idx,o.base_quote_idx,o.ton_quote_idx)=?
 UNION ALL
 SELECT order_id,quote_idx,event_id,stage,reason,payer_id FROM receipts WHERE order_id=? AND event_id=?
)
SELECT o.order_no,o.merchant_id,o.merchant_name,o.amount_usd,o.created_at,o.expires_at,UTC_TIMESTAMP(3) as_of,
 COALESCE(origin.quote_idx,k.quote_idx) quote_idx,COALESCE(k.payer_id,s.payer_id,b.payer_id,t.payer_id,d.user_id,o.sol_payer_id,0) payer_id,
 COALESCE(d.snapshot_json,s.snapshot_json,b.snapshot_json,origin.snapshot_json,t.snapshot_json,'{}') snapshot,
 COALESCE(e.asset_id,sd.asset_id,bd.asset_id,'') asset_id,
 COALESCE(s.balance_usd,b.balance_usd,origin.combined_balance_usd,NULLIF(t.combined_balance_usd,0)) balance_usd,
 ph.amount principal_held,fh.amount failure_held,ch.amount change_held,rh.amount return_held,fund.amount funding_held,
 IF(k.event_id=0,COALESCE(sd.execution_state,bd.state,td.state,s.state,b.state,''),
    COALESCE(sp.state,bp.state,tc.failure_state,'')) execution,
 IF(k.event_id=0,COALESCE(sd.tx_signature,bd.tx_hash,td.dispatch_hash,''),
    COALESCE(sp.signature,bp.tx_hash,tc.body_hash,'')) signature,
 IF(k.event_id=0,CASE WHEN bd.id IS NOT NULL THEN '` + paymentreview.BasePayment + `'
   WHEN td.id IS NOT NULL THEN '` + paymentreview.TONPayment + `' ELSE '` + paymentreview.Payment + `' END,
   CASE WHEN bp.id IS NOT NULL THEN '` + paymentreview.BaseRefund + `'
   WHEN tc.quote_idx IS NOT NULL THEN '` + paymentreview.TONRefund + `' ELSE '` + paymentreview.Refund + `' END) review_kind,
 IF(k.event_id=0,COALESCE(sd.id,bd.id,td.id,0),COALESCE(sp.id,bp.id,t.id,0)) history_source,
 IF(rv.review_after<=UTC_TIMESTAMP(3),rv.source_id,0) review_source,
 COALESCE(rv.review_after,IF(k.event_id=0,sd.review_after,NULL)) review_after,
 COALESCE(rv.last_valid_height,IF(k.event_id=0,sd.last_valid_height,sp.last_valid_height),0) last_valid_height,
 COALESCE(rv.checked_slot,IF(k.event_id=0,JSON_EXTRACT(s.expiry_scan_json,'$.CheckedSlot'),NULL),0) checked_slot,
 COALESCE(k.stage,'') receipt_state,COALESCE(sr.responsibility,br.responsibility,
    IF(t.return_event_id IS NOT NULL,JSON_UNQUOTE(JSON_EXTRACT(t.snapshot_json,'$.Responsibility')),NULL),'') responsibility,
 COALESCE(k.reason,'') reason,COALESCE(x.signature,'') receipt_signature,COALESCE(e.event_kind,'') event_kind,
 COALESCE(e.instruction_index,0) position,COALESCE(x.network,'') network,COALESCE(x.slot,0) slot,
 e.created_at observed_at,COALESCE(NULLIF(e.source_owner,''),e.source_account,'') sender,
 COALESCE(NULLIF(e.recipient_owner,''),e.recipient_account,'') receiver,
 COALESCE(e.amount_atoms,'') atoms,COALESCE(e.decimals,0) places
 FROM target k JOIN merchant_order o ON o.id=k.order_id
 LEFT JOIN deposit_quote_confirmation d ON d.quote_idx=k.quote_idx
 LEFT JOIN merchant_combined_sol_quote s ON s.quote_idx=k.quote_idx AND s.order_id=k.order_id
 LEFT JOIN merchant_combined_base_quote b ON b.quote_idx=k.quote_idx AND b.order_id=k.order_id
 LEFT JOIN merchant_ton_fee_quote t ON t.quote_idx=k.quote_idx AND t.order_id=k.order_id
 LEFT JOIN merchant_ton_fee_quote origin ON origin.id=t.return_origin_id AND origin.order_id=k.order_id AND origin.payer_id=k.payer_id
 LEFT JOIN sol_deposit_order sd ON sd.quote_idx=k.quote_idx
 LEFT JOIN base_deposit_order bd ON bd.quote_idx=k.quote_idx
 LEFT JOIN ton_deposit_order td ON td.quote_idx=k.quote_idx
 LEFT JOIN merchant_base_gas_grant fg ON fg.quote_idx=k.quote_idx AND fg.purpose='payment'
 LEFT JOIN merchant_base_gas_grant cg ON cg.quote_idx=k.quote_idx AND cg.purpose='change'
 LEFT JOIN chain_transfer_event e ON e.id=k.event_id
 LEFT JOIN chain_observed_transaction x ON x.id=e.transaction_id
 LEFT JOIN merchant_combined_sol_return sr ON sr.event_id=e.id AND sr.attempt_id=s.id
 LEFT JOIN merchant_combined_base_return br ON br.event_id=e.id AND br.attempt_id=b.id
 LEFT JOIN solana_payout sp ON sp.id=sr.payout_id
 LEFT JOIN base_payout bp ON bp.id=br.payout_id
 LEFT JOIN merchant_ton_change tc ON tc.quote_idx=t.quote_idx AND t.return_event_id=e.id
 LEFT JOIN account_hold ph ON ph.id=COALESCE(s.principal_hold_id,b.principal_hold_id,t.principal_hold_id) AND ph.status=?
 LEFT JOIN account_hold fh ON fh.id=COALESCE(s.failure_hold_id,sd.failure_fee_hold_id,fg.hold_id,t.failure_hold_id) AND fh.status=?
 LEFT JOIN account_hold ch ON ch.id=COALESCE(cg.hold_id,IF(k.event_id=0,t.change_hold_id,NULL)) AND ch.status=?
 LEFT JOIN account_hold rh ON rh.id=COALESCE(sr.fee_hold_id,br.fee_hold_id,IF(k.event_id<>0,t.change_hold_id,NULL)) AND rh.status=?
 LEFT JOIN account_hold fund ON fund.id=sr.funding_hold_id AND fund.status=?
 LEFT JOIN (` + paymentreview.OpenSQL + `) rv ON rv.order_id=k.order_id AND rv.quote_idx=k.quote_idx AND rv.event_id=k.event_id`

func (r PaymentReview) reviewKey() paymentreview.Key {
	return paymentreview.Key{Kind: r.ReviewKind, SourceID: r.ReviewSource, Signature: r.Signature}
}

func (s *Service) reviewSource(ctx context.Context, actor Actor, target ReviewTarget) (r PaymentReview, order int64, err error) {
	if actor.Realm != Admin {
		return r, 0, apperror.New(apperror.PermissionDenied, nil)
	}
	if _, err = s.check(ctx, s.store, actor, true, false); err != nil {
		return
	}
	order, err = s.Decode(OrderRealm, target.OrderIdx)
	if err != nil || order <= 0 || (target.QuoteIdx == "") == (target.EventIdx == "") {
		return r, 0, apperror.New(apperror.InvalidArgument, err)
	}
	var event int64
	if target.EventIdx != "" {
		event, err = s.Decode(TransferEventRealm, target.EventIdx)
		if err != nil || event <= 0 {
			return r, 0, apperror.New(apperror.InvalidArgument, err)
		}
	} else if !orderToken.MatchString(target.QuoteIdx) {
		return r, 0, apperror.New(apperror.InvalidArgument, nil)
	}
	err = s.store.conn.QueryRowCtx(ctx, &r, paymentReviewSQL, WorkReturning, order, OrderProcessing, target.QuoteIdx, order, event, account.HoldHeld, account.HoldHeld, account.HoldHeld, account.HoldHeld, account.HoldHeld)
	if errors.Is(err, sql.ErrNoRows) {
		err = apperror.New(apperror.NotFound, err)
	}
	return
}

func (s *Service) AdminPaymentReview(ctx context.Context, actor Actor, target ReviewTarget) (PaymentReview, error) {
	r, order, err := s.reviewSource(ctx, actor, target)
	if err != nil {
		return PaymentReview{}, err
	}
	if r.MerchantIdx, err = s.Idx(MerchantProfile, r.MerchantID); err != nil {
		return PaymentReview{}, err
	}
	if r.UserIdx, err = s.Idx(Product, r.UserID); err != nil {
		return PaymentReview{}, err
	}
	// TON reserves and returns retain the original preview with nested execution terms.
	var quote struct {
		ReviewTerms
		Execution *ReviewTerms
	}
	if err = json.Unmarshal([]byte(r.Snapshot), &quote); err != nil {
		return PaymentReview{}, fmt.Errorf("payment review quote %s: %w", r.QuoteIdx, err)
	}
	r.Terms = quote.ReviewTerms
	if quote.Execution != nil {
		r.Terms = *quote.Execution
	}
	if r.Asset == "" {
		r.Asset = r.Terms.AssetID
	}
	if target.EventIdx != "" {
		if r.Quantity, err = receiptQuantity(r.Atoms, r.Places); err != nil {
			return PaymentReview{}, err
		}
	}
	if target.EventIdx == "" && r.ReviewKind == paymentreview.Payment && r.Execution == deposit.SolFinalized {
		if err = s.inspectMerchantSolCredit(ctx, &r, order, target.OrderIdx); err != nil {
			return PaymentReview{}, err
		}
	}
	if r.HistorySource > 0 && r.Signature != "" {
		key := r.reviewKey()
		key.SourceID = r.HistorySource
		r.History, err = paymentreview.New(s.store.conn, s.tx).History(ctx, key)
	}
	return r, err
}

func (s *Service) AssignPaymentReview(ctx context.Context, actor Actor, target ReviewTarget, signature string, revision int64, in paymentreview.Assignment) error {
	r, order, err := s.reviewSource(ctx, actor, target)
	if err != nil {
		return err
	}
	return s.assignEvidence(ctx, actor, actionAssignReview, OrderRealm, order, r.reviewKey(), signature, revision, in)
}

func (s *Service) assignEvidence(ctx context.Context, actor Actor, action string, realm Realm, id int64, key paymentreview.Key, signature string, revision int64, in paymentreview.Assignment) error {
	u := &Account{Id: id}
	var err error
	in.Operator, err = s.Idx(Admin, actor.ID)
	if err != nil {
		return err
	}
	in.MissingEvidence = strings.TrimSpace(in.MissingEvidence)
	reason := in.MissingEvidence
	if !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > 512 {
		reason = ""
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, actor, true, true); e != nil {
			return e
		}
		if key.SourceID == 0 || signature != key.Signature {
			return apperror.New(apperror.Conflict, paymentreview.ErrInactive)
		}
		added, e := paymentreview.AssignInSession(ctx, tx, key, revision, in)
		switch {
		case errors.Is(e, paymentreview.ErrInvalid):
			return apperror.New(apperror.InvalidArgument, e)
		case errors.Is(e, paymentreview.ErrInactive), errors.Is(e, paymentreview.ErrRevision):
			return apperror.New(apperror.Conflict, e)
		case e != nil || !added:
			return e
		}
		before := fmt.Sprintf("%s %s v%d", key.Kind, signature, revision)
		after := fmt.Sprintf("v%d %s %s", revision+1, strings.TrimSpace(in.Owner), in.NextCheck.UTC().Format(time.RFC3339Nano))
		return s.audit(ctx, m, actor, action, realm, u, before, after, reason, ResultSuccess)
	})
	if err != nil {
		return s.failure(ctx, actor, action, realm, u, reason, err)
	}
	return nil
}
