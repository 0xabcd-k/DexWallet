package deposit

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"errors"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (r BaseReturn) matches(p *pm.BasePayout) bool {
	return r.PayoutId.Valid && r.PayoutId.Int64 == p.Id && p.RequestKey == r.key(r.PayoutAttempt) && p.AssetId == chainassets.BaseSepoliaETH && p.WeiAmount == r.Amount && p.Recipient == r.From && p.Sender == r.Collector && p.MerchantBudgetWei.Valid
}

// Observe never signs. A later attempt requires a separate command naming
// the finalized revert and an explicit attribution of its network cost.
func (s *BaseReturns) Observe(ctx context.Context, send *chainsend.Base, hash string) (*pm.BasePayout, error) {
	r, err := s.Find(ctx, hash)
	if err != nil {
		return nil, err
	}
	p, err := send.Find(ctx, r.key(r.PayoutAttempt))
	if err != nil {
		return nil, err
	}
	if !r.matches(p) {
		return nil, returnConflict("refund differs from independent receipt")
	}
	return send.Step(ctx, p.RequestKey)
}

type BaseReturnLimits struct {
	IncomingHash, PreviousHash, AmountWei string
	MaxFeeWei                             *big.Int
}

func (s *BaseReturns) Sign(ctx context.Context, chain *chainassets.Service, send *chainsend.Base, limits BaseReturnLimits, key *ecdsa.PrivateKey) (*pm.BasePayout, error) {
	r, err := s.Find(ctx, limits.IncomingHash)
	if err != nil {
		return nil, err
	}
	if r.Eligibility != bm.CombinedReturnVerified || !r.ReviewedAt.Valid || limits.AmountWei != r.Amount || limits.MaxFeeWei == nil || limits.MaxFeeWei.Sign() <= 0 || limits.MaxFeeWei.BitLen() > 256 {
		return nil, returnConflict("verified receipt, full amount and fee budget required")
	}
	attempt := r.PayoutAttempt
	if r.PayoutId.Valid {
		prior, err := send.Find(ctx, r.key(attempt))
		if err != nil {
			return nil, err
		}
		if !r.matches(prior) {
			return nil, returnConflict("unexpected refund payout")
		}
		if prior.State != chainsend.BaseFailed {
			return prior, nil
		}
		if prior.MerchantCostDecision == "" || prior.TxHash != limits.PreviousHash {
			return nil, returnConflict("reviewed original failure hash required")
		}
		attempt++
	} else if limits.PreviousHash != "" {
		return nil, returnConflict("no prior refund")
	}
	cap := limits.MaxFeeWei
	if r.Responsibility == bm.CombinedReturnPayer {
		remaining, err := r.remaining()
		if err != nil {
			return nil, err
		}
		if remaining.Sign() == 0 {
			return nil, returnConflict("cumulative refund fee exhausted")
		}
		cap = minWei(cap, remaining)
	} else if r.Responsibility != bm.CombinedReturnPlatform {
		return nil, returnConflict("missing refund decision")
	}
	amount, ok := new(big.Int).SetString(r.Amount, 10)
	if !ok {
		return nil, errors.New("invalid ETH receipt amount")
	}
	envelope, expiry, err := chain.MerchantBaseChangeEnvelope(ctx, chainassets.BaseSepoliaETH, r.Collector, r.From, amount, cap)
	if err != nil {
		return nil, err
	}
	signing := chainsend.BaseWithdrawalSigning{
		BaseTransfer: chainsend.BaseTransfer{AssetID: chainassets.BaseSepoliaETH, Recipient: r.From, WeiAmount: r.Amount},
		Sender:       r.Collector, Nonce: envelope.Nonce, GasLimit: envelope.Gas, MaxFeePerGas: decimal.NewFromBigInt(envelope.GasFeeCap, 0), PriorityFeePerGas: decimal.NewFromBigInt(envelope.GasTipCap, 0), ExpiresAt: expiry,
	}
	err = s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		locked, err := findReturn(ctx, sqlx.NewSqlConnFromSession(tx), r.Hash, 0, "", true)
		if err != nil {
			return err
		}
		if locked.PayoutId != r.PayoutId || locked.FeeQuoteIdx != r.FeeQuoteIdx || locked.AuthorizedAt != r.AuthorizedAt || locked.UsedWei != r.UsedWei || locked.ReturnedAt.Valid {
			return returnConflict("refund changed while preparing payout")
		}
		hold := locked.FeeHoldId
		if locked.Responsibility == bm.CombinedReturnPayer && !locked.PayoutId.Valid {
			if !time.Now().Before(locked.QuoteExpiresAt.Time) {
				return returnConflict("expired refund fee consent")
			}
			if locked.FeeCapUsd.Decimal.IsPositive() {
				id, err := s.ledger.Hold(ctx, tx, account.HoldRequest{UserID: r.Payer, BusinessType: account.BusinessCombinedBaseReturn, BusinessID: r.Id, Amount: locked.FeeCapUsd.Decimal})
				if err != nil {
					return err
				}
				hold = sql.NullInt64{Int64: id, Valid: true}
			}
		}
		id, _, err := send.InsertMerchantChange(ctx, tx, r.key(attempt), signing, key)
		if err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE base_payout SET merchant_budget_wei=? WHERE id=?", cap.String(), id); err != nil {
			return err
		}
		res, err := tx.ExecCtx(ctx, `UPDATE merchant_combined_base_return SET fee_hold_id=?,payout_id=?,payout_attempt=? WHERE id=?
     AND (responsibility=? OR payout_id IS NOT NULL OR quote_expires_at>UTC_TIMESTAMP(3))`, hold, id, attempt, r.Id, bm.CombinedReturnPlatform)
		if err != nil {
			return err
		}
		if n, e := res.RowsAffected(); e != nil || n != 1 {
			return returnConflict("refund quote expired before signing")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return send.Find(ctx, r.key(attempt))
}

// Both manual observation and the normal Base recovery worker use this transaction.
func (s *BaseExecution) settleIndependentReturn(ctx context.Context, p *pm.BasePayout, stored chainreceipt.Stored, failure *chainreceipt.BasePayoutFailure) error {
	facts := stored.Receipt.Transaction
	state, recovery := chainsend.BaseConfirmed, chainsend.RecoveryConfirmed
	if failure != nil {
		facts = failure.Transaction()
		state, recovery = chainsend.BaseFailed, chainsend.RecoveryFailed
	} else if e := stored.Receipt.Event; e.AssetID != chainassets.BaseSepoliaETH || e.Kind != chainreceipt.EVMValue || e.Atoms != p.WeiAmount || e.SourceOwner != p.Sender || e.RecipientOwner != p.Recipient {
		return errors.New("independent refund does not match verified transfer")
	}
	if facts.Network != chainassets.BaseSepolia || facts.Signature != p.TxHash || facts.FeePayer != p.Sender || facts.Slot <= 0 {
		return errors.New("independent refund requires original transaction")
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var r BaseReturn
		err := tx.QueryRowCtx(ctx, &r, returnSelect+" WHERE r.payout_id=? FOR UPDATE", p.Id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var saved pm.BasePayout
		if err = tx.QueryRowCtx(ctx, &saved, "SELECT * FROM base_payout WHERE id=? FOR UPDATE", p.Id); err != nil {
			return err
		}
		if saved.TxHash != p.TxHash || saved.RequestKey != p.RequestKey {
			return returnConflict("different refund transaction")
		}
		if saved.State == state && saved.MerchantReturnFeeWei.String == facts.FeeAtoms {
			return nil
		}
		if !r.matches(&saved) || (saved.State != chainsend.Signed && saved.State != chainsend.Submitted) {
			return returnConflict("inactive Base refund")
		}
		_, err = tx.ExecCtx(ctx, `UPDATE base_payout SET state=?,merchant_return_fee_wei=?,recovery_state=?,recovery_lease_until=NULL,recovery_checked_at=UTC_TIMESTAMP(6),recovery_error='' WHERE id=?`, state, facts.FeeAtoms, recovery, p.Id)
		if err != nil {
			return err
		}
		if state == chainsend.BaseFailed {
			return nil
		}
		saved.State = state
		saved.MerchantReturnFeeWei = sql.NullString{String: facts.FeeAtoms, Valid: true}
		return applyReturnCost(ctx, tx, s.ledger, r, &saved, BaseGasOrdinary, "")
	})
}

func (s *BaseReturns) AssessFailure(ctx context.Context, hash, payoutHash, decision, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > 512 || (decision != BaseGasOrdinary && decision != BaseGasPlatformFault) {
		return errors.New("failure attribution and evidence required")
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		r, err := findReturn(ctx, sqlx.NewSqlConnFromSession(tx), hash, 0, "", true)
		if err != nil {
			return err
		}
		var p pm.BasePayout
		if err = tx.QueryRowCtx(ctx, &p, "SELECT * FROM base_payout WHERE tx_hash=? FOR UPDATE", payoutHash); err != nil {
			return err
		}
		if p.State != chainsend.BaseFailed || !strings.HasPrefix(p.RequestKey, r.keyPrefix()) {
			return returnConflict("no verified refund failure for this receipt")
		}
		if p.MerchantCostDecision != "" {
			if p.MerchantCostDecision == decision && p.MerchantCostReason == reason {
				return nil
			}
			return returnConflict("different refund cost attribution")
		}
		return applyReturnCost(ctx, tx, s.ledger, r, &p, decision, reason)
	})
}

func applyReturnCost(ctx context.Context, tx sqlx.Session, ledger *account.Service, r BaseReturn, p *pm.BasePayout, decision, reason string) error {
	if !r.matches(p) || r.ReturnedAt.Valid || p.MerchantCostDecision != "" {
		return returnConflict("inactive refund attempt")
	}
	cost, ok := new(big.Int).SetString(p.MerchantReturnFeeWei.String, 10)
	budget, valid := new(big.Int).SetString(p.MerchantBudgetWei.String, 10)
	if !ok || cost.Sign() < 0 || cost.BitLen() > 256 || !valid || budget.Sign() <= 0 {
		return errors.New("invalid Base refund cost")
	}
	used := new(big.Int)
	charged := decimal.Zero
	if r.Responsibility == bm.CombinedReturnPayer {
		remaining, err := r.remaining()
		if err != nil {
			return err
		}
		if budget.Cmp(remaining) > 0 || r.FeeHoldId.Valid != r.FeeCapUsd.Decimal.IsPositive() {
			return returnConflict("return grant changed")
		}
		used.SetString(r.UsedWei, 10)
		if decision == BaseGasOrdinary {
			used.Add(used, minWei(cost, budget))
		}
		charged = decimal.NewFromBigInt(used, -18).Mul(r.UsdPerEth.Decimal).Truncate(2)
	} else if r.Responsibility != bm.CombinedReturnPlatform {
		return returnConflict("missing responsibility")
	}
	if _, err := tx.ExecCtx(ctx, "UPDATE base_payout SET merchant_cost_decision=?,merchant_cost_reason=? WHERE id=?", decision, reason, p.Id); err != nil {
		return err
	}
	// Once fully spent, the ordinary fees are final even though the full ETH
	// remains payable. Do not strand a USD hold with no usable retry budget.
	if p.State != chainsend.BaseConfirmed && used.String() != r.FeeCapWei {
		_, err := tx.ExecCtx(ctx, "UPDATE merchant_combined_base_return SET used_wei=? WHERE id=?", used.String(), r.Id)
		return err
	}
	if r.FeeHoldId.Valid {
		var credits []account.Entry
		if charged.IsPositive() {
			credits = []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: charged}}
		}
		if _, err := ledger.ConsumeWithReturn(ctx, tx, r.FeeHoldId.Int64, credits, r.FeeCapUsd.Decimal.Sub(charged)); err != nil {
			return err
		}
	}
	_, err := tx.ExecCtx(ctx, "UPDATE merchant_combined_base_return SET used_wei=?,charged_usd=?,returned_at=IF(?,UTC_TIMESTAMP(3),NULL) WHERE id=?", used.String(), charged, p.State == chainsend.BaseConfirmed, r.Id)
	return err
}
