package deposit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/0xabcd-k/DexWallet/backend/event"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	accountmodel "github.com/0xabcd-k/DexWallet/backend/model/account"
	merchant "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Settle only the receipt previously reserved by this merchant order. A signed
// transaction with unknown outcome keeps the checkout occupied across retries.
func SettleMerchantSol(ctx context.Context, tx *transaction.Runner, ledger *account.Service, idx, merchantOrder string) error {
	if merchantOrder == "" || !idxSyntax.MatchString(idx) {
		return errors.New("merchant and quote required")
	}
	return tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
		conn := sqlx.NewSqlConnFromSession(session)
		rows := model.NewSolDepositOrderModel(conn)
		o, err := rows.LockByQuoteIdx(ctx, idx)
		if err != nil {
			return err
		}
		quote, err := model.NewDepositQuoteConfirmationModel(conn).FindOne(ctx, idx)
		if err != nil {
			return err
		}
		var q chainassets.DepositPreview
		if err = json.Unmarshal([]byte(quote.SnapshotJson), &q); err != nil {
			return err
		}
		if q.MerchantOrderIdx != merchantOrder || q.QuoteIdx != idx || q.SolOrderIdx != o.OrderIdx || q.SolMessage != o.MessageBase64 || q.MessageSHA256 != o.MessageSha256 || o.AssetId != q.AssetID {
			return errors.New("merchant SOL settlement order mismatch")
		}
		payment, err := q.MerchantSolPayment()
		if err != nil {
			return err
		}
		terms := payment.Terms
		if _, err = terms.Check(q, q.FeePayer, o.UserSignature); err != nil {
			return err
		}
		unsigned := o.ExecutionState == SolReview && !o.TxSignature.Valid && o.SponsorPolicy == ""
		final := o.ExecutionState == SolFailed || o.ExecutionState == SolFinalized
		verified := final && o.TxSignature.Valid && o.FinalizedSlot > 0 && o.SponsorPolicy == devnetSponsorPolicy && o.ActualLamportsFee == terms.FeeLamports && o.ActualFundingLamports >= 0 && o.ActualFundingLamports <= terms.MaxFundingLamports && (o.ExecutionState != SolFailed || o.ActualFundingLamports == 0)
		expired := o.ExecutionState == SolExpiredUnpaid && q.CombinedBalanceUSD != ""
		if !unsigned && !verified && !expired {
			return ErrSolNotFinalized
		}
		var order struct {
			ID       int64           `db:"id"`
			Merchant int64           `db:"merchant_id"`
			Payer    int64           `db:"sol_payer_id"`
			State    string          `db:"state"`
			Amount   decimal.Decimal `db:"amount_usd"`
		}
		failed := unsigned || expired || o.ExecutionState == SolFailed
		err = conn.QueryRowCtx(ctx, &order, "SELECT id,merchant_id,sol_payer_id,state,amount_usd FROM merchant_order WHERE sol_quote_idx=? FOR UPDATE", idx)
		// A later attempt may already own a released checkout.
		if failed && errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if order.Payer != quote.UserId || (q.CombinedBalanceUSD == "" && order.Amount.StringFixed(2) != q.TargetUSD) {
			return errors.New("merchant principal or payer mismatch")
		}
		if o.CreditVoucherId.Valid && order.State == merchant.OrderPaid && !failed {
			return nil
		}
		if failed && (order.State == merchant.OrderOpen || order.State == merchant.OrderClosed) && !o.CreditVoucherId.Valid {
			return nil
		}
		if order.State != merchant.OrderProcessing || o.CreditVoucherId.Valid {
			return errors.New("merchant order no longer reserved for settlement")
		}
		if q.CombinedBalanceUSD != "" {
			if err = resolveCombinedPrincipal(ctx, session, ledger, order.ID, order.Amount, o, q, failed); err != nil {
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
		if err = checkSolReceiptAvailable(ctx, session, o); err != nil {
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
		if err = rows.MarkCredited(ctx, o.Id, voucher, order.Amount); err != nil {
			return err
		}
		return event.AppendMerchantPaid(ctx, session, event.MerchantSolPaid, order.ID, event.MerchantSolPaidVersion, event.MerchantPayment{MerchantID: order.Merchant, PayerID: order.Payer, VoucherID: voucher, AmountUSD: order.Amount.StringFixed(2)})
	})
}

// The balance share clears into the same account that funds the full merchant
// voucher. Its net debit is exactly the chain share. Both postings, fee release,
// merchant payable and outbox commit in the enclosing settlement transaction.
func resolveCombinedPrincipal(ctx context.Context, tx sqlx.Session, ledger *account.Service, orderID int64, total decimal.Decimal, o *model.SolDepositOrder, q chainassets.DepositPreview, failed bool) error {
	var r merchant.MerchantCombinedSolQuote
	if err := tx.QueryRowCtx(ctx, &r, `SELECT c.* FROM merchant_combined_sol_quote c JOIN merchant_order m ON m.combined_attempt_id=c.id
 WHERE m.id=? AND c.order_id=m.id AND c.payer_id=m.sol_payer_id AND c.quote_idx=? FOR UPDATE`, orderID, o.QuoteIdx); err != nil {
		return err
	}
	if r.State != merchant.CombinedSolAccepted || r.BalanceUsd.StringFixed(2) != q.CombinedBalanceUSD || total.Sub(r.BalanceUsd).StringFixed(2) != q.TargetUSD || !r.PrincipalHoldId.Valid || r.FailureHoldId != o.FailureFeeHoldId || r.FailureCapUsd.StringFixed(2) != q.SolFailureFeeCapUSD {
		return errors.New("combined SOL settlement differs from original reservation")
	}
	if o.ExecutionState == SolExpiredUnpaid {
		if err := checkNoObservedSol(ctx, tx, o.TxSignature.String); err != nil {
			return err
		}
		if err := checkCombinedSolExpiryProof(r, q, o); err != nil {
			return err
		}
	}
	state := merchant.CombinedSolSettled
	if failed {
		state = merchant.CombinedSolFailed
		if _, err := ledger.Release(ctx, tx, r.PrincipalHoldId.Int64, accountmodel.HoldNotExecuted); err != nil {
			return err
		}
		if _, err := tx.ExecCtx(ctx, "UPDATE merchant_order SET combined_attempt_id=NULL WHERE id=?", orderID); err != nil {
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
