package deposit

import (
	"context"
	"database/sql"
	"errors"
	"math/big"

	"github.com/0xabcd-k/DexWallet/backend/event"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	merchant "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type merchantBaseNode interface {
	BroadcastCheckedBase(context.Context, *types.Transaction, chainassets.DepositPreview, string, func() error) error
	MerchantBaseNonceUsed(context.Context, chainassets.DepositPreview, string) (bool, error)
}

const BaseMerchantFailed = BaseFailed

func (s *BaseExecution) settleMerchant(ctx context.Context, o *model.BaseDepositOrder, payer int64, q chainassets.DepositPreview, r chainreceipt.Receipt, failed bool) error {
	terms, err := q.MerchantBasePayment()
	if err != nil {
		return err
	}
	unsigned := !o.TxHash.Valid
	fee := new(big.Int)
	if unsigned {
		if !failed || o.State != Accepted {
			return errors.New("unexpected unsigned merchant settlement")
		}
	} else {
		var ok bool
		fee, ok = new(big.Int).SetString(r.Transaction.FeeAtoms, 10)
		if !ok || fee.Sign() < 0 || r.Transaction.Slot <= 0 || r.Transaction.Signature != o.TxHash.String {
			return errors.New("verified original transaction and fee required")
		}
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var state string
		if err := tx.QueryRowCtx(ctx, &state, "SELECT state FROM base_deposit_order WHERE id=? FOR UPDATE", o.Id); err != nil {
			return err
		}
		if state == BaseMerchantFailed || state == BaseCredited {
			return nil
		}
		if unsigned && state != Accepted {
			return nil
		} // Concurrent signer won. Observe its original wire.
		if !unsigned && state != BaseSigned && state != BaseReview {
			return errors.New("unexpected signed merchant state")
		}
		return s.postMerchantOutcome(ctx, tx, o, payer, q, r, fee, terms, failed)
	})
}

func (s *BaseExecution) releaseUnsentMerchant(ctx context.Context, o *model.BaseDepositOrder, payer int64, q chainassets.DepositPreview) error {
	terms, err := q.MerchantBasePayment()
	if err != nil {
		return err
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var state string
		if err := tx.QueryRowCtx(ctx, &state, "SELECT state FROM base_deposit_order WHERE id=? FOR UPDATE", o.Id); err != nil {
			return err
		}
		if state != BaseSigned && state != BaseReview {
			return nil
		}
		var started bool
		if err := tx.QueryRowCtx(ctx, &started, "SELECT broadcast_started_at IS NOT NULL FROM merchant_base_payment WHERE quote_idx=? FOR UPDATE", o.QuoteIdx); err != nil {
			return err
		}
		if started {
			_, err := tx.ExecCtx(ctx, "UPDATE base_deposit_order SET state=? WHERE id=?", BaseReview, o.Id)
			return err
		}
		if _, err := tx.ExecCtx(ctx, "DELETE FROM merchant_base_nonce WHERE request_key=?", "merchant-pay:"+o.QuoteIdx); err != nil {
			return err
		}
		return s.postMerchantOutcome(ctx, tx, o, payer, q, chainreceipt.Receipt{}, new(big.Int), terms, true)
	})
}

func (s *BaseExecution) postMerchantOutcome(ctx context.Context, tx sqlx.Session, o *model.BaseDepositOrder, payer int64, q chainassets.DepositPreview, r chainreceipt.Receipt, fee *big.Int, terms chainassets.MerchantBaseTerms, failed bool) error {
	var err error
	var order struct {
		ID       int64           `db:"id"`
		Combined sql.NullInt64   `db:"combined_base_id"`
		Merchant int64           `db:"merchant_id"`
		Payer    int64           `db:"payer_id"`
		State    string          `db:"state"`
		Amount   decimal.Decimal `db:"amount_usd"`
	}
	if err := tx.QueryRowCtx(ctx, &order, `SELECT m.id,m.combined_base_id,m.merchant_id,b.payer_id,m.state,m.amount_usd FROM merchant_order m JOIN merchant_base_payment b ON b.order_id=m.id AND b.quote_idx=m.base_quote_idx WHERE b.quote_idx=? FOR UPDATE`, o.QuoteIdx); err != nil {
		return err
	}
	if order.State != merchant.OrderProcessing || order.Payer != payer || order.Combined.Valid != (q.CombinedBalanceUSD != "") || (!order.Combined.Valid && order.Amount.StringFixed(2) != q.TargetUSD) {
		return errors.New("merchant payment reservation differs from quote")
	}
	if order.Combined.Valid {
		var c merchant.MerchantCombinedBaseQuote
		if err = tx.QueryRowCtx(ctx, &c, "SELECT * FROM merchant_combined_base_quote WHERE id=? AND order_id=? AND payer_id=? AND quote_idx=? FOR UPDATE", order.Combined.Int64, order.ID, payer, o.QuoteIdx); err != nil {
			return err
		}
		if c.State != merchant.CombinedBaseAccepted || !c.PrincipalHoldId.Valid || c.BalanceUsd.StringFixed(2) != q.CombinedBalanceUSD || order.Amount.Sub(c.BalanceUsd).StringFixed(2) != q.TargetUSD || q.BasePaymentCapUSD == "" || q.BaseChangeCapUSD == "" || !chainassets.IsBaseWithdrawalAsset(q.AssetID) || o.AssetId != q.AssetID {
			return errors.New("combined Base order differs from held amounts")
		}
		next := merchant.CombinedBaseSettled
		if failed {
			next = merchant.CombinedBaseFailed
			_, err = s.ledger.Release(ctx, tx, c.PrincipalHoldId.Int64, am.HoldNotExecuted)
		} else {
			// Together with the full payable below, clearing funds only the chain share.
			_, err = s.ledger.Consume(ctx, tx, c.PrincipalHoldId.Int64, []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: c.BalanceUsd}})
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE merchant_combined_base_quote SET state=? WHERE id=?", next, c.Id); err != nil {
			return err
		}
	}
	charged, refund, usd := decimal.Zero, decimal.Zero, decimal.Zero
	if failed {
		if _, err = tx.ExecCtx(ctx, "UPDATE base_deposit_order SET state=?,actual_fee_wei=?,finalized_height=?,sponsor_nonce=IF(?=0,NULL,sponsor_nonce) WHERE id=?", BaseMerchantFailed, fee.String(), r.Transaction.Slot, r.Transaction.Slot, o.Id); err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE merchant_order SET state=?,combined_base_id=NULL WHERE id=?", merchant.OrderOpen, order.ID); err != nil {
			return err
		}
	} else {
		if r.Event.Atoms != terms.Principal.Add(terms.FeeCap).Shift(terms.Decimals).String() {
			return errors.New("merchant gross differs from verified receipt")
		}
		charged, refund, usd = terms.Settle(fee)
		voucher, err := s.ledger.Post(ctx, tx, account.Posting{Source: account.Source{Type: account.BusinessPayment, ID: order.ID, Action: account.ActionPost}, Entries: []account.Entry{{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: order.Amount}, {System: account.SystemMerchantPayable, Side: account.SideCredit, Amount: order.Amount}}})
		if err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, "INSERT INTO merchant_payable(merchant_id,balance_usd) VALUES(?,?) ON DUPLICATE KEY UPDATE balance_usd=balance_usd+?", order.Merchant, order.Amount, order.Amount); err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE merchant_order SET state=?,paid_fee_usd=? WHERE id=?", merchant.OrderPaid, usd.String(), order.ID); err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE base_deposit_order SET state=?,actual_fee_wei=?,finalized_height=?,credit_voucher_id=?,credited_usd=? WHERE id=?", BaseCredited, fee.String(), r.Transaction.Slot, voucher, order.Amount, o.Id); err != nil {
			return err
		}
		if err = event.AppendMerchantPaid(ctx, tx, event.MerchantBasePaid, order.ID, event.MerchantBasePaidVersion, event.MerchantPayment{MerchantID: order.Merchant, PayerID: payer, VoucherID: voucher, AmountUSD: order.Amount.StringFixed(2)}); err != nil {
			return err
		}
	}
	if err = s.paymentGrants(ctx, tx, q, failed, r.Transaction.Slot, refund); err != nil {
		return err
	}
	_, err = tx.ExecCtx(ctx, "UPDATE merchant_base_payment SET settled_at=UTC_TIMESTAMP(3),charged_atoms=?,refund_atoms=? WHERE quote_idx=?", charged.Shift(terms.Decimals).String(), refund.Shift(terms.Decimals).String(), o.QuoteIdx)
	return err
}

func (s *BaseExecution) markMerchantBroadcast(ctx context.Context, idx string) error {
	res, e := s.conn.ExecCtx(ctx, `UPDATE merchant_base_payment SET broadcast_started_at=UTC_TIMESTAMP(3) WHERE quote_idx=? AND settled_at IS NULL AND broadcast_started_at IS NULL`, idx)
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e != nil || n > 0 {
		return e
	}
	var active bool
	if e = s.conn.QueryRowCtx(ctx, &active, "SELECT EXISTS(SELECT 1 FROM merchant_base_payment WHERE quote_idx=? AND settled_at IS NULL AND broadcast_started_at IS NOT NULL)", idx); e != nil {
		return e
	}
	if !active {
		return errors.New("merchant execution disabled")
	}
	return nil
}
