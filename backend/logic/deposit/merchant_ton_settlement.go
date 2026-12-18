package deposit

import (
	"context"
	"database/sql"
	"errors"

	"github.com/0xabcd-k/DexWallet/backend/event"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	dm "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Merchant change is independent of whether its return transfer has completed.
func merchantTONCosts(q chainassets.DepositPreview, total, storage int64) (charged decimal.Decimal, change int64, usd decimal.Decimal, err error) {
	rate, rateErr := decimal.NewFromString(q.GasUSDPerCoin)
	budget, budgetErr := decimal.NewFromString(q.MaxGas)
	if rateErr != nil || !rate.IsPositive() || budgetErr != nil || !budget.IsPositive() || storage < 0 || storage > total {
		return decimal.Zero, 0, decimal.Zero, errors.New("invalid merchant TON network fee")
	}
	charged = decimal.Min(budget, decimal.New(total-storage, -9))
	nano := budget.Sub(charged).Shift(9)
	if !nano.IsInteger() || !nano.BigInt().IsInt64() {
		return decimal.Zero, 0, decimal.Zero, errors.New("invalid merchant change")
	}
	return charged, nano.IntPart(), charged.Mul(rate), nil
}

// Called after verifying the complete transfer trace, under the TON order lock.
func (s *TonExecution) creditMerchantTON(ctx context.Context, tx sqlx.Session, o dm.TonDepositOrder, q chainassets.DepositPreview, r chainreceipt.Receipt, total, storage, surplus int64, jetton *chainreceipt.TONJettonCosts) error {
	var order model.MerchantOrder
	if err := tx.QueryRowCtx(ctx, &order, "SELECT * FROM merchant_order WHERE ton_quote_idx=? FOR UPDATE", q.QuoteIdx); err != nil {
		return err
	}
	var grant model.MerchantTonFeeQuote
	if err := tx.QueryRowCtx(ctx, &grant, "SELECT * FROM merchant_ton_fee_quote WHERE quote_idx=? AND order_id=? FOR UPDATE", q.QuoteIdx, order.Id); err != nil {
		return err
	}
	if order.State != model.OrderProcessing || !grant.AcceptedAt.Valid || grant.FailureHoldId != o.FailureFeeHoldId || order.AmountUsd.Sub(grant.CombinedBalanceUsd).StringFixed(2) != q.TargetUSD || order.CombinedTonId.Valid != (q.CombinedBalanceUSD != "") {
		return errors.New("TON receipt differs from reserved merchant order")
	}
	if order.CombinedTonId.Valid {
		if order.CombinedTonId.Int64 != grant.Id || !grant.PrincipalHoldId.Valid || grant.CombinedBalanceUsd.StringFixed(2) != q.CombinedBalanceUSD || (q.AssetID != chainassets.TONTestnetNative && q.AssetID != chainassets.TONDepositTestUSDT) {
			return errors.New("TON balance reservation differs from original payment")
		}
		if _, err := s.ledger.Consume(ctx, tx, grant.PrincipalHoldId.Int64, []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: grant.CombinedBalanceUsd}}); err != nil {
			return err
		}
	}
	var senderPaid, excess, reserve sql.NullInt64
	var changeUpdate string
	var changeAmount any
	var chargedUSD decimal.Decimal
	var changeDue bool
	if jetton != nil {
		charged, change, err := q.MerchantJettonSettlement(r.Event.Atoms, total, storage, jetton.SenderPaid)
		if err != nil {
			return err
		}
		changeUpdate = "UPDATE merchant_ton_fee_quote SET change_due_usdt=? WHERE id=?"
		chargedUSD, changeAmount, changeDue = charged, change, change.IsPositive()
		senderPaid = sql.NullInt64{Int64: jetton.SenderPaid, Valid: true}
		excess = sql.NullInt64{Int64: jetton.Excess, Valid: true}
		reserve = sql.NullInt64{Int64: jetton.Reserve, Valid: true}
	} else {
		if q.AssetID != chainassets.TONTestnetNative {
			return errors.New("missing merchant Jetton receipt costs")
		}
		_, change, usd, err := merchantTONCosts(q, total, storage)
		if err != nil {
			return err
		}
		changeUpdate = "UPDATE merchant_ton_fee_quote SET change_due_nano=? WHERE id=?"
		chargedUSD, changeAmount, changeDue = usd, change, change > 0
	}
	voucher, err := s.ledger.Post(ctx, tx, account.Posting{Source: account.Source{Type: account.BusinessPayment, ID: order.Id, Action: account.ActionPost}, Entries: []account.Entry{{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: order.AmountUsd}, {System: account.SystemMerchantPayable, Side: account.SideCredit, Amount: order.AmountUsd}}})
	if err != nil {
		return err
	}
	if _, err = tx.ExecCtx(ctx, "INSERT INTO merchant_payable(merchant_id,balance_usd) VALUES(?,?) ON DUPLICATE KEY UPDATE balance_usd=balance_usd+?", order.MerchantId, order.AmountUsd, order.AmountUsd); err != nil {
		return err
	}
	if _, err = tx.ExecCtx(ctx, "UPDATE merchant_order SET state=?,paid_fee_usd=? WHERE id=?", model.OrderPaid, chargedUSD.String(), order.Id); err != nil {
		return err
	}
	if _, err = tx.ExecCtx(ctx, "UPDATE ton_deposit_order SET state=?,receive_hash=?,actual_fee_nano=?,platform_storage_nano=?,relay_surplus_nano=?,jetton_excess_nano=?,jetton_reserve_nano=?,jetton_sender_fee_nano=?,credit_voucher_id=?,credited_usd=? WHERE id=?", TonCredited, r.Transaction.Signature, total, storage, surplus, excess, reserve, senderPaid, voucher, order.AmountUsd, o.Id); err != nil {
		return err
	}
	if _, err = tx.ExecCtx(ctx, changeUpdate, changeAmount, grant.Id); err != nil {
		return err
	}
	if !changeDue && grant.ChangeHoldId.Valid {
		if _, err = s.ledger.Release(ctx, tx, grant.ChangeHoldId.Int64, am.HoldNotExecuted); err != nil {
			return err
		}
	}
	return event.AppendMerchantPaid(ctx, tx, event.MerchantTONPaid, order.Id, event.MerchantTONPaidVersion, event.MerchantPayment{MerchantID: order.MerchantId, PayerID: grant.PayerId, VoucherID: voucher, AmountUSD: order.AmountUsd.StringFixed(2)})
}

// A proven unsent or finally failed payment can no longer require change.
// Keep the last attempt visible until another payment takes the open order.
func (s *TonExecution) releaseMerchantTONOrder(ctx context.Context, tx sqlx.Session, q chainassets.DepositPreview) error {
	if q.MerchantOrderIdx == "" {
		return nil
	}
	var id int64
	err := tx.QueryRowCtx(ctx, &id, "SELECT id FROM merchant_order WHERE ton_quote_idx=? AND state=? FOR UPDATE", q.QuoteIdx, model.OrderProcessing)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var grant model.MerchantTonFeeQuote
	if err = tx.QueryRowCtx(ctx, &grant, "SELECT * FROM merchant_ton_fee_quote WHERE order_id=? AND quote_idx=? FOR UPDATE", id, q.QuoteIdx); err != nil {
		return err
	}
	if grant.PrincipalHoldId.Valid {
		if q.CombinedBalanceUSD != grant.CombinedBalanceUsd.StringFixed(2) {
			return errors.New("incorrect failed TON split")
		}
		if _, err = s.ledger.Release(ctx, tx, grant.PrincipalHoldId.Int64, am.HoldNotExecuted); err != nil {
			return err
		}
	}
	if grant.ChangeHoldId.Valid {
		if _, err = s.ledger.Release(ctx, tx, grant.ChangeHoldId.Int64, am.HoldNotExecuted); err != nil {
			return err
		}
	}
	_, err = tx.ExecCtx(ctx, "UPDATE merchant_order SET state=?,combined_ton_id=NULL WHERE id=?", model.OrderOpen, id)
	return err
}
