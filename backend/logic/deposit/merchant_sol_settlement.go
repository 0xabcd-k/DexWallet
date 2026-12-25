package deposit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/event"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	accountmodel "github.com/0xabcd-k/DexWallet/backend/model/account"
	merchant "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

var ErrMerchantSolEvidence = errors.New("merchant SOL payment does not match the reserved checkout")

type merchantSolOrder struct {
	ID       int64           `db:"id"`
	Merchant int64           `db:"merchant_id"`
	Payer    int64           `db:"sol_payer_id"`
	State    string          `db:"state"`
	Amount   decimal.Decimal `db:"amount_usd"`
	Accepted sql.NullTime    `db:"sol_accepted_at"`
	Expires  time.Time       `db:"expires_at"`
	Combined sql.NullInt64   `db:"combined_attempt_id"`
}

type MerchantSolSettlement struct {
	Source   SolCreditSource
	Order    merchantSolOrder
	Quote    chainassets.DepositPreview
	payment  chainassets.MerchantSolPayment
	failed   bool
	combined merchant.MerchantCombinedSolQuote
	session  sqlx.Session
}

// Both recovery paths lock the signed leg first, then its reserved checkout.
func readMerchantSol(ctx context.Context, session sqlx.Session, idx, merchantOrder string, lock bool) (MerchantSolSettlement, error) {
	var m MerchantSolSettlement
	if merchantOrder == "" || !idxSyntax.MatchString(idx) {
		return m, ErrMerchantSolEvidence
	}
	suffix := ""
	if lock {
		m.session = session
		suffix = " FOR UPDATE"
	}
	if err := session.QueryRowCtx(ctx, &m.Source, "SELECT "+SolCreditColumns+SolCreditFrom+" WHERE o.quote_idx=?"+suffix, idx); err != nil {
		return m, err
	}
	if err := m.verifyPayment(merchantOrder); err != nil {
		return m, fmt.Errorf("%w: %w", ErrMerchantSolEvidence, err)
	}
	err := session.QueryRowCtx(ctx, &m.Order, "SELECT id,merchant_id,sol_payer_id,state,amount_usd,sol_accepted_at,expires_at,combined_attempt_id FROM merchant_order WHERE sol_quote_idx=?"+suffix, idx)
	// A later attempt may already own a released checkout.
	if m.failed && errors.Is(err, sql.ErrNoRows) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	o, q, order := &m.Source, m.Quote, m.Order
	if order.Payer != o.PayerID || (q.CombinedBalanceUSD == "" && order.Amount.StringFixed(2) != q.TargetUSD) {
		return m, ErrMerchantSolEvidence
	}
	if order.State == merchant.OrderProcessing && q.CombinedBalanceUSD != "" {
		err = session.QueryRowCtx(ctx, &m.combined, "SELECT * FROM merchant_combined_sol_quote WHERE id=? AND order_id=? AND payer_id=? AND quote_idx=?"+suffix, order.Combined, order.ID, order.Payer, o.QuoteIdx)
		if err != nil {
			return m, err
		}
		c := m.combined
		if c.State != merchant.CombinedSolAccepted || c.BalanceUsd.StringFixed(2) != q.CombinedBalanceUSD ||
			order.Amount.Sub(c.BalanceUsd).StringFixed(2) != q.TargetUSD || !c.PrincipalHoldId.Valid ||
			c.FailureHoldId != o.FailureFeeHoldId || c.FailureCapUsd.StringFixed(2) != q.SolFailureFeeCapUSD {
			return m, ErrMerchantSolEvidence
		}
	}
	if m.failed {
		if o.CreditVoucherId.Valid || (order.State != merchant.OrderOpen && order.State != merchant.OrderClosed && order.State != merchant.OrderProcessing) {
			return m, ErrMerchantSolEvidence
		}
		return m, nil
	}
	if !order.Accepted.Valid || !order.Accepted.Time.Equal(o.AcceptedAt.Time) || !order.Accepted.Time.Before(order.Expires) ||
		order.Combined.Valid != (q.CombinedBalanceUSD != "") {
		return m, ErrMerchantSolEvidence
	}
	if o.CreditVoucherId.Valid {
		if order.State != merchant.OrderPaid || !o.CreditedAt.Valid || !o.CreditedUsd.Valid || !o.CreditedUsd.Decimal.Equal(order.Amount) {
			return m, ErrMerchantSolEvidence
		}
		return m, nil
	}
	if order.State != merchant.OrderProcessing {
		return m, ErrMerchantSolEvidence
	}
	if err := m.checkHolds(ctx, session, suffix); err != nil {
		return m, err
	}
	return m, checkSolReceiptAvailable(ctx, session, &o.SolDepositOrder)
}

func (m *MerchantSolSettlement) verifyPayment(merchantOrder string) error {
	o := &m.Source
	if err := json.Unmarshal([]byte(o.Snapshot), &m.Quote); err != nil {
		return err
	}
	q := m.Quote
	if q.MerchantOrderIdx != merchantOrder || q.QuoteIdx != o.QuoteIdx || q.SolOrderIdx != o.OrderIdx || q.SolMessage != o.MessageBase64 || q.MessageSHA256 != o.MessageSha256 || o.AssetId != q.AssetID {
		return errors.New("merchant SOL settlement order mismatch")
	}
	payment, err := q.MerchantSolPayment()
	if err != nil {
		return err
	}
	m.payment = payment
	terms := payment.Terms
	if _, err = terms.Check(q, q.FeePayer, o.UserSignature); err != nil {
		return err
	}
	unsigned := o.ExecutionState == SolReview && !o.TxSignature.Valid && o.SponsorPolicy == ""
	expired := o.ExecutionState == SolExpiredUnpaid && q.CombinedBalanceUSD != ""
	m.failed = unsigned || expired || o.ExecutionState == SolFailed
	if unsigned || expired {
		return nil
	}
	if !m.failed {
		if err = o.checkFinalized(q); err != nil {
			return err
		}
	} else if !o.TxSignature.Valid || o.FinalizedSlot <= 0 || o.SponsorPolicy != devnetSponsorPolicy || o.ActualFundingLamports != 0 {
		return ErrSolNotFinalized
	}
	if o.ActualLamportsFee != terms.FeeLamports || o.ActualFundingLamports < 0 || o.ActualFundingLamports > terms.MaxFundingLamports {
		return ErrSolNotFinalized
	}
	return nil
}

// A held amount from another user or another attempt cannot fund this order.
func (m *MerchantSolSettlement) checkHolds(ctx context.Context, session sqlx.Session, suffix string) error {
	o, q, order := &m.Source, m.Quote, m.Order
	if o.FailureFeeOutcome != "" {
		return ErrMerchantSolEvidence
	}
	check := func(id int64, business account.BusinessType, source int64, amount decimal.Decimal) error {
		var held int64
		err := session.QueryRowCtx(ctx, &held, `SELECT h.id FROM account_hold h
		  WHERE h.id=? AND h.business_type=? AND h.business_id=? AND h.status=? AND h.amount=?
		  AND h.account_id=(SELECT id FROM user_account WHERE user_id=? AND kind=?)`+suffix,
			id, business, source, accountmodel.HoldHeld, amount, order.Payer, accountmodel.KindUSD)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrMerchantSolEvidence
		}
		return err
	}
	feeType, source := account.BusinessSolGasFee, o.Id
	if order.Combined.Valid {
		c := m.combined
		if err := check(c.PrincipalHoldId.Int64, account.BusinessCombinedSolPrincipal, c.Id, c.BalanceUsd); err != nil {
			return err
		}
		feeType, source = account.BusinessCombinedSolFailure, c.Id
	}
	if q.SolFailureFeeCapUSD == "" && !o.FailureFeeCapUsd.Valid && !o.FailureFeeHoldId.Valid {
		return nil
	}
	cap, err := acceptedSolGasBudget(&o.SolDepositOrder, q)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrMerchantSolEvidence, err)
	}
	if cap.IsPositive() {
		return check(o.FailureFeeHoldId.Int64, feeType, source, cap)
	}
	return nil
}

// A review may only complete a successful payment. Failed and unresolved
// attempts remain under the execution worker's original recovery policy.
func MerchantSolCredit(ctx context.Context, session sqlx.Session, idx, order string, lock bool) (MerchantSolSettlement, error) {
	m, err := readMerchantSol(ctx, session, idx, order, lock)
	if err == nil && m.failed {
		err = ErrSolNotFinalized
	}
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, chainreceipt.ErrReceiveConflict) || errors.Is(err, ErrSolNotFinalized) {
		return m, fmt.Errorf("%w: %w", ErrMerchantSolEvidence, err)
	}
	return m, err
}

func SettleMerchantSol(ctx context.Context, tx *transaction.Runner, ledger *account.Service, idx, merchantOrder string) error {
	return tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
		m, err := readMerchantSol(ctx, session, idx, merchantOrder, true)
		if err != nil {
			return err
		}
		return m.Post(ctx, ledger)
	})
}

// Post uses the same transaction that locked the source, checkout and holds.
func (m *MerchantSolSettlement) Post(ctx context.Context, ledger *account.Service) error {
	session := m.session
	if session == nil {
		return errors.New("merchant SOL posting requires a locked payment")
	}
	o, q, order, payment, failed := &m.Source.SolDepositOrder, m.Quote, m.Order, m.payment, m.failed
	if order.State != merchant.OrderProcessing {
		return nil
	}
	var err error
	if q.CombinedBalanceUSD != "" {
		if err = m.resolveCombinedPrincipal(ctx, ledger); err != nil {
			return err
		}
	}
	if err = settleSolGas(ctx, session, ledger, o, q, "", ""); err != nil {
		return err
	}
	if failed {
		_, err = session.ExecCtx(ctx, "UPDATE merchant_order SET state=?,sol_accepted_at=NULL WHERE id=?", merchant.OrderOpen, order.ID)
		return err
	}
	voucher, err := ledger.Post(ctx, session, account.Posting{Source: account.Source{Type: account.BusinessPayment, ID: order.ID, Action: account.ActionPost}, Entries: []account.Entry{{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: order.Amount}, {System: account.SystemMerchantPayable, Side: account.SideCredit, Amount: order.Amount}}})
	if err != nil {
		return err
	}
	if _, err = session.ExecCtx(ctx, `INSERT INTO merchant_payable(merchant_id,balance_usd) VALUES(?,?) ON DUPLICATE KEY UPDATE balance_usd=balance_usd+?`, order.Merchant, order.Amount, order.Amount); err != nil {
		return err
	}
	if _, err = session.ExecCtx(ctx, "UPDATE merchant_order SET state=?,paid_fee_usd=? WHERE id=?", merchant.OrderPaid, payment.ChargedFeeUSD.String(), order.ID); err != nil {
		return err
	}
	if err = model.NewSolDepositOrderModel(sqlx.NewSqlConnFromSession(session)).MarkCredited(ctx, o.Id, voucher, order.Amount); err != nil {
		return err
	}
	return event.AppendMerchantPaid(ctx, session, event.MerchantSolPaid, order.ID, event.MerchantSolPaidVersion, event.MerchantPayment{MerchantID: order.Merchant, PayerID: order.Payer, VoucherID: voucher, AmountUSD: order.Amount.StringFixed(2)})
}

// The balance share clears into the same account that funds the full merchant
// voucher. Its net debit is exactly the chain share. Both postings, fee release,
// merchant payable and outbox commit in the enclosing settlement transaction.
func (m *MerchantSolSettlement) resolveCombinedPrincipal(ctx context.Context, ledger *account.Service) error {
	r, tx, o := m.combined, m.session, &m.Source.SolDepositOrder
	if o.ExecutionState == SolExpiredUnpaid {
		if err := checkNoObservedSol(ctx, tx, o.TxSignature.String); err != nil {
			return err
		}
		if err := checkCombinedSolExpiryProof(r, m.Quote, o); err != nil {
			return err
		}
	}
	state := merchant.CombinedSolSettled
	if m.failed {
		state = merchant.CombinedSolFailed
		if _, err := ledger.Release(ctx, tx, r.PrincipalHoldId.Int64, accountmodel.HoldNotExecuted); err != nil {
			return err
		}
		if _, err := tx.ExecCtx(ctx, "UPDATE merchant_order SET combined_attempt_id=NULL WHERE id=?", m.Order.ID); err != nil {
			return err
		}
	} else {
		if _, err := ledger.Consume(ctx, tx, r.PrincipalHoldId.Int64, []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: r.BalanceUsd}}); err != nil {
			return err
		}
	}
	_, err := tx.ExecCtx(ctx, "UPDATE merchant_combined_sol_quote SET state=? WHERE id=?", state, r.Id)
	return err
}
