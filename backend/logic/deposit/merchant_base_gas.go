package deposit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	payout "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	dm "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	BaseGasPayment         = "payment"
	BaseGasChange          = "change"
	BaseGasOrdinary        = "ordinary"
	BaseGasPlatformFault   = "platform_fault"
	baseGasUnsent          = "not_executed"
	baseGasOnChain         = "covered_on_chain"
	baseGasOrdinaryFailure = "ordinary_failure"
	baseGasReturned        = "returned"
	baseGasBudgetUsed      = "budget_used"
)

func ReserveMerchantBaseGas(ctx context.Context, tx sqlx.Session, ledger *account.Service, payer int64, q chainassets.DepositPreview) error {
	if q.BasePaymentCapUSD == "" && q.BaseChangeCapUSD == "" {
		return nil
	}
	budgets, err := q.BaseGasBudgets()
	if err != nil || q.FeeFundingPending || q.BasePaymentCapUSD != budgets.PaymentUSD.StringFixed(2) || q.BaseChangeCapUSD != budgets.ChangeUSD.StringFixed(2) {
		return errors.New("Base fee authorization differs from quote")
	}
	for _, leg := range []struct {
		purpose string
		cap     decimal.Decimal
	}{{BaseGasPayment, budgets.PaymentUSD}, {BaseGasChange, budgets.ChangeUSD}} {
		res, err := tx.ExecCtx(ctx, "INSERT INTO merchant_base_gas_grant(quote_idx,purpose,cap_usd) SELECT quote_idx,?,? FROM merchant_base_payment WHERE quote_idx=? AND payer_id=?", leg.purpose, leg.cap.StringFixed(2), q.QuoteIdx, payer)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if id <= 0 {
			return errors.New("missing accepted merchant fee grant")
		}
		if leg.cap.IsZero() {
			continue
		}
		hold, err := ledger.Hold(ctx, tx, account.HoldRequest{UserID: payer, BusinessType: account.BusinessBaseGasFee, BusinessID: id, Amount: leg.cap})
		if err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE merchant_base_gas_grant SET hold_id=? WHERE id=?", hold, id); err != nil {
			return err
		}
	}
	return nil
}

type baseFeeGrant struct {
	model.MerchantBaseGasGrant
	limit, used *big.Int
	rate        decimal.Decimal
}

func lockBaseGrant(ctx context.Context, tx sqlx.Session, q chainassets.DepositPreview, purpose string) (*baseFeeGrant, error) {
	budgets, err := q.BaseGasBudgets()
	if err != nil {
		return nil, err
	}
	cap, limit := budgets.PaymentUSD, budgets.PaymentWei
	if purpose == BaseGasChange {
		cap, limit = budgets.ChangeUSD, budgets.ChangeWei
	}
	var g baseFeeGrant
	err = tx.QueryRowCtx(ctx, &g.MerchantBaseGasGrant, "SELECT * FROM merchant_base_gas_grant WHERE quote_idx=? AND purpose=? FOR UPDATE", q.QuoteIdx, purpose)
	if err != nil {
		return nil, err
	}
	used, ok := new(big.Int).SetString(g.UsedWei, 10)
	if !ok || used.Sign() < 0 || used.Cmp(limit) > 0 || !cap.Equal(g.CapUsd) || cap.IsPositive() != g.HoldId.Valid || budgets.PaymentUSD.StringFixed(2) != q.BasePaymentCapUSD || budgets.ChangeUSD.StringFixed(2) != q.BaseChangeCapUSD {
		return nil, errors.New("Base grant differs from accepted quote")
	}
	g.limit, g.used, g.rate = limit, used, budgets.ETHRate
	return &g, nil
}

func (g *baseFeeGrant) remaining() *big.Int { return new(big.Int).Sub(g.limit, g.used) }
func (g *baseFeeGrant) addCost(actual *big.Int) {
	if actual.Cmp(g.remaining()) >= 0 {
		g.used.Set(g.limit)
	} else {
		g.used.Add(g.used, actual)
	}
}
func (g *baseFeeGrant) finish(ctx context.Context, tx sqlx.Session, ledger *account.Service, outcome, reason string) error {
	if g.Outcome != "" {
		if g.Outcome != outcome || g.ReviewReason != reason {
			return errors.New("different final Base fee decision")
		}
		return nil
	}
	charged := decimal.NewFromBigInt(g.used, -18).Mul(g.rate).Truncate(2)
	if g.HoldId.Valid {
		var credits []account.Entry
		if charged.IsPositive() {
			credits = []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: charged}}
		}
		if _, err := ledger.ConsumeWithReturn(ctx, tx, g.HoldId.Int64, credits, g.CapUsd.Sub(charged)); err != nil {
			return err
		}
	}
	_, err := tx.ExecCtx(ctx, "UPDATE merchant_base_gas_grant SET used_wei=?,outcome=?,charged_usd=?,review_reason=? WHERE id=?", g.used.String(), outcome, charged.StringFixed(2), reason, g.Id)
	return err
}

func (s *BaseExecution) paymentGrants(ctx context.Context, tx sqlx.Session, q chainassets.DepositPreview, failed bool, height int64, refund decimal.Decimal) error {
	if q.BasePaymentCapUSD == "" {
		return nil
	}
	main, err := lockBaseGrant(ctx, tx, q, BaseGasPayment)
	if err != nil {
		return err
	}
	change, err := lockBaseGrant(ctx, tx, q, BaseGasChange)
	if err != nil {
		return err
	}
	if !failed {
		if err = main.finish(ctx, tx, s.ledger, baseGasOnChain, ""); err != nil {
			return err
		}
	} else if height == 0 {
		if err = main.finish(ctx, tx, s.ledger, baseGasUnsent, ""); err != nil {
			return err
		}
	}
	if failed || refund.IsZero() {
		return change.finish(ctx, tx, s.ledger, baseGasUnsent, "")
	}
	return nil
}

// A refund payout may be recovered by the generic scanner. Its finalized row
// is sufficient to settle the original grant after a crash, without a signer.
func (s *BaseExecution) recordChangeCost(ctx context.Context, tx sqlx.Session, q chainassets.DepositPreview, key, hash, decision, reason string) error {
	g, err := lockBaseGrant(ctx, tx, q, BaseGasChange)
	if err != nil {
		return err
	}
	var p payout.BasePayout
	if err = tx.QueryRowCtx(ctx, &p, "SELECT * FROM base_payout WHERE request_key=? FOR UPDATE", key); err != nil {
		return err
	}
	if !strings.HasPrefix(key, chainsend.MerchantChangePrefix+q.QuoteIdx+":") || p.TxHash != hash || !p.MerchantBudgetWei.Valid || !strings.EqualFold(p.Recipient, q.WalletAddress) || !strings.EqualFold(p.Sender, q.FeePayer) || p.AssetId != q.AssetID {
		return errors.New("refund differs from original Base order")
	}
	if p.State != chainsend.BaseConfirmed && p.State != chainsend.BaseFailed {
		return errors.New("Base change has no final receipt")
	}
	if p.MerchantCostDecision != "" {
		if decision != "" && (decision != p.MerchantCostDecision || p.MerchantCostReason != reason) {
			return errors.New("different final Base change decision")
		}
		return nil
	}
	actual, ok := new(big.Int).SetString(p.MerchantReturnFeeWei.String, 10)
	if !ok || !p.MerchantReturnFeeWei.Valid || actual.Sign() < 0 || actual.BitLen() > 256 || g.Outcome != "" {
		return errors.New("missing verified Base return cost or open grant")
	}
	budget, ok := new(big.Int).SetString(p.MerchantBudgetWei.String, 10)
	if !ok || budget.Sign() <= 0 || budget.Cmp(g.remaining()) > 0 {
		return errors.New("refund attempt exceeds remaining authorization")
	}
	if decision == "" {
		if p.State == chainsend.BaseFailed || actual.Cmp(budget) > 0 {
			return nil
		}
		decision = BaseGasOrdinary
	}
	if decision == BaseGasOrdinary {
		g.addCost(minWei(actual, budget))
	}
	if _, err = tx.ExecCtx(ctx, "UPDATE base_payout SET merchant_cost_decision=?,merchant_cost_reason=? WHERE id=?", decision, reason, p.Id); err != nil {
		return err
	}
	if p.State == chainsend.BaseConfirmed {
		return g.finish(ctx, tx, s.ledger, baseGasReturned, reason)
	}
	if g.remaining().Sign() == 0 {
		return g.finish(ctx, tx, s.ledger, baseGasBudgetUsed, reason)
	}
	_, err = tx.ExecCtx(ctx, "UPDATE merchant_base_gas_grant SET used_wei=? WHERE id=?", g.used.String(), g.Id)
	return err
}

func minWei(a, b *big.Int) *big.Int {
	if a.Cmp(b) < 0 {
		return a
	}
	return b
}

// Manual decisions require both the quote and the hash of the finalized wire.
// A conflicting replay cannot overwrite the prior decision or charge a second time.
func (s *BaseExecution) ResolveMerchantGas(ctx context.Context, idx, purpose, hash, decision, reason string) error {
	reason = strings.TrimSpace(reason)
	if !idxSyntax.MatchString(idx) || (purpose != BaseGasChange && purpose != BaseGasPayment) || (decision != BaseGasOrdinary && decision != BaseGasPlatformFault) || len(hash) != 66 || reason == "" || utf8.RuneCountInString(reason) > 512 {
		return errors.New("quote, original final hash, purpose, decision and evidence required")
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var o dm.BaseDepositOrder
		if err := tx.QueryRowCtx(ctx, &o, "SELECT * FROM base_deposit_order WHERE quote_idx=? FOR UPDATE", idx); err != nil {
			return err
		}
		var snapshot string
		if err := tx.QueryRowCtx(ctx, &snapshot, "SELECT q.snapshot_json FROM deposit_quote_confirmation q JOIN merchant_base_payment b USING(quote_idx) WHERE b.quote_idx=? AND b.payer_id=q.user_id FOR UPDATE", idx); err != nil {
			return err
		}
		var q chainassets.DepositPreview
		if err := json.Unmarshal([]byte(snapshot), &q); err != nil {
			return err
		}
		if q.QuoteIdx != idx || q.BasePaymentCapUSD == "" {
			return errors.New("order has no Base gas authorization")
		}
		if purpose == BaseGasChange {
			var key string
			if err := tx.QueryRowCtx(ctx, &key, "SELECT request_key FROM base_payout WHERE tx_hash=?", hash); err != nil {
				return err
			}
			return s.recordChangeCost(ctx, tx, q, key, hash, decision, reason)
		}
		if o.State != BaseMerchantFailed || o.FinalizedHeight <= 0 || !o.TxHash.Valid || o.TxHash.String != hash {
			return errors.New("original finalized payment failure required")
		}
		g, err := lockBaseGrant(ctx, tx, q, BaseGasPayment)
		if err != nil {
			return err
		}
		actual, ok := new(big.Int).SetString(o.ActualFeeWei, 10)
		if !ok || actual.Sign() < 0 || actual.BitLen() > 256 {
			return errors.New("invalid finalized payment fee")
		}
		outcome := BaseGasPlatformFault
		if decision == BaseGasOrdinary {
			outcome = baseGasOrdinaryFailure
			g.addCost(actual)
		}
		return g.finish(ctx, tx, s.ledger, outcome, reason)
	})
}

// SettleMerchantChange commits the verified payout and its fee decision in
// one transaction. A finalized revert keeps the refund payable for review.
func (s *BaseExecution) SettleMerchantChange(ctx context.Context, p *payout.BasePayout, stored chainreceipt.Stored, failure *chainreceipt.BasePayoutFailure) error {
	if strings.HasPrefix(p.RequestKey, baseReturnPrefix) {
		return s.settleIndependentReturn(ctx, p, stored, failure)
	}
	prefix, _, ok := strings.Cut(strings.TrimPrefix(p.RequestKey, chainsend.MerchantChangePrefix), ":")
	if !ok || !idxSyntax.MatchString(prefix) || !p.MerchantBudgetWei.Valid {
		return errors.New("missing merchant refund grant")
	}
	facts := stored.Receipt.Transaction
	state, recovery := chainsend.BaseConfirmed, chainsend.RecoveryConfirmed
	var index sql.NullInt64
	if failure != nil {
		facts = failure.Transaction()
		state, recovery = chainsend.BaseFailed, chainsend.RecoveryFailed
	} else if p.TokenAtoms != "" {
		index = sql.NullInt64{Int64: int64(stored.Receipt.Event.Instruction), Valid: true}
	}
	if facts.Signature != p.TxHash || !strings.EqualFold(facts.FeePayer, p.Sender) || facts.Slot <= 0 {
		return errors.New("unverified original refund")
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var link struct {
			Snapshot string `db:"snapshot"`
			Atoms    string `db:"refund_atoms"`
			Attempt  int    `db:"refund_attempt"`
		}
		if err := tx.QueryRowCtx(ctx, &link, "SELECT q.snapshot_json AS snapshot,b.refund_atoms,b.refund_attempt FROM merchant_base_payment b JOIN deposit_quote_confirmation q USING(quote_idx) WHERE quote_idx=? FOR UPDATE", prefix); err != nil {
			return err
		}
		var q chainassets.DepositPreview
		if err := json.Unmarshal([]byte(link.Snapshot), &q); err != nil {
			return err
		}
		want := p.WeiAmount
		if p.TokenAtoms != "" {
			want = p.TokenAtoms
		}
		if q.QuoteIdx != prefix || want != link.Atoms {
			return errors.New("refund differs from merchant change due")
		}
		current := p.RequestKey == fmt.Sprintf("%s%s:%d", chainsend.MerchantChangePrefix, prefix, link.Attempt)
		if current {
			res, err := tx.ExecCtx(ctx, "UPDATE base_payout SET state=?,transfer_log_index=?,merchant_return_fee_wei=?,recovery_state=?,recovery_lease_until=NULL,recovery_checked_at=UTC_TIMESTAMP(6),recovery_error='' WHERE id=? AND request_key=? AND tx_hash=? AND state IN ('signed','submitted')", state, index, facts.FeeAtoms, recovery, p.Id, p.RequestKey, p.TxHash)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 1 {
				return s.recordChangeCost(ctx, tx, q, p.RequestKey, p.TxHash, "", "")
			}
		}
		// Concurrent recovery must agree with the stored final evidence, even
		// if a later attempt has already started.
		var same bool
		err := tx.QueryRowCtx(ctx, &same, `SELECT EXISTS(SELECT 1 FROM base_payout WHERE id=? AND request_key=? AND tx_hash=?
			AND state=? AND merchant_return_fee_wei=? AND transfer_log_index <=> ? AND (? OR merchant_cost_decision<>''))`,
			p.Id, p.RequestKey, p.TxHash, state, facts.FeeAtoms, index, current)
		if err != nil {
			return err
		}
		if !same {
			return errors.New("refund recovery differs from stored final evidence")
		}
		return nil
	})
}

// Release both fee holds without charging when a combined reservation never reached signing.
func ReleaseUnsignedBaseGas(ctx context.Context, tx sqlx.Session, ledger *account.Service, q chainassets.DepositPreview, reason string) error {
	for _, purpose := range []string{BaseGasPayment, BaseGasChange} {
		g, err := lockBaseGrant(ctx, tx, q, purpose)
		if err != nil {
			return err
		}
		if g.Outcome != "" || g.used.Sign() != 0 {
			return errors.New("Base reservation already used")
		}
		if g.HoldId.Valid {
			if _, err = ledger.Release(ctx, tx, g.HoldId.Int64, reason); err != nil {
				return err
			}
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE merchant_base_gas_grant SET outcome=?,charged_usd=0 WHERE id=?", baseGasUnsent, g.Id); err != nil {
			return err
		}
	}
	return nil
}
