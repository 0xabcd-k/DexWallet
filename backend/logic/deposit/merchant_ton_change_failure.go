package deposit

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	tonChangeAwaitingReview  = "awaiting_review"
	tonChangeRetryReady      = "retry_ready"
	tonChangeBudgetExhausted = "budget_exhausted"
)

type tonReturnBudget struct {
	nano      int64
	rate, usd decimal.Decimal
}

func merchantReturnBudget(q chainassets.DepositPreview, g *model.MerchantTonFeeQuote) (tonReturnBudget, error) {
	var b tonReturnBudget
	n, e1 := decimal.NewFromString(q.TONChangeBudget)
	rate, e2 := decimal.NewFromString(q.GasUSDPerCoin)
	usd, e3 := decimal.NewFromString(q.TONChangeCapUSD)
	atoms := n.Shift(9)
	if g.ReturnEventId.Valid {
		var terms chainreceipt.TONReturnTerms
		if err := json.Unmarshal([]byte(g.SnapshotJson), &terms); err != nil {
			return b, err
		}
		if terms.Responsibility == model.CombinedReturnPlatform {
			if g.ChangeHoldId.Valid || !usd.IsZero() || terms.FeeCapNano <= 0 {
				return b, errors.New("platform refund cannot use payer funds")
			}
			return tonReturnBudget{nano: terms.FeeCapNano}, nil
		}
		if terms.Responsibility != model.CombinedReturnPayer {
			return b, errors.New("unreviewed independent refund")
		}
	}
	if e1 != nil || e2 != nil || e3 != nil || !rate.IsPositive() || !atoms.IsPositive() || !atoms.IsInteger() || !atoms.BigInt().IsInt64() || !usd.Equal(n.Mul(rate).Truncate(2)) || g.ChangeHoldId.Valid != usd.IsPositive() || q.QuoteIdx != g.QuoteIdx {
		return b, errors.New("invalid original merchant change budget")
	}
	return tonReturnBudget{atoms.IntPart(), rate, usd}, nil
}

// The current attempt row is locked. Round the cumulative necessary cost only once.
func (s *TonExecution) settleMerchantReturnBudget(ctx context.Context, tx sqlx.Session, g *model.MerchantTonFeeQuote, b tonReturnBudget, used int64) (decimal.Decimal, error) {
	if used < 0 || used > b.nano {
		return decimal.Zero, errors.New("return cost outside original budget")
	}
	charged := decimal.New(used, -9).Mul(b.rate).Truncate(2)
	if g.ChangeHoldId.Valid {
		var entries []account.Entry
		if charged.IsPositive() {
			entries = []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: charged}}
		}
		_, err := s.ledger.ConsumeWithReturn(ctx, tx, g.ChangeHoldId.Int64, entries, b.usd.Sub(charged))
		return charged, err
	}
	return charged, nil
}

func (s *TonExecution) recordMerchantReturnFailure(ctx context.Context, row *model.MerchantTonChange, f *chainreceipt.TONMerchantReturnNotSent, e chainassets.TONEvidence) error {
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var c model.MerchantTonChange
		if err := tx.QueryRowCtx(ctx, &c, "SELECT * FROM merchant_ton_change WHERE quote_idx=? FOR UPDATE", row.QuoteIdx); err != nil {
			return err
		}
		// A concurrent recovery may already have recorded or reviewed the failure.
		if c.BodyHash != row.BodyHash || c.FailureState != "" {
			return nil
		}
		if c.ReceiveHash.Valid || !c.BroadcastAt.Valid {
			return errors.New("failure requires the original broadcast return")
		}
		if _, err := tx.ExecCtx(ctx, `INSERT INTO merchant_ton_change_failure(body_hash,quote_idx,sender_tx,seqno,valid_until,sent_nano,platform_signature,fee_nano,storage_nano,platform_shortfall,evidence_json)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)`, c.BodyHash, c.QuoteIdx, f.SenderTx, c.Seqno, c.ValidUntil, c.SentNano, c.PlatformSignature, f.FeeNano, f.StorageNano, f.PlatformShortfall, raw); err != nil {
			return err
		}
		_, err := tx.ExecCtx(ctx, "UPDATE merchant_ton_change SET failure_state=? WHERE quote_idx=?", tonChangeAwaitingReview, c.QuoteIdx)
		return err
	})
}

// ResolveMerchantReturnGas applies a decision to a specific verified failure. An old
// decision can be replayed after another attempt, but never changed or charged twice.
func (s *TonExecution) ResolveMerchantReturnGas(ctx context.Context, idx, hash, decision, reason string) error {
	reason = strings.TrimSpace(reason)
	if !idxSyntax.MatchString(idx) || len(hash) != 64 || reason == "" || utf8.RuneCountInString(reason) > 512 || (decision != TonGasPlatformFault && decision != TonGasOrdinaryFailure) {
		return errors.New("original quote, return dispatch, decision and reason required")
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var c model.MerchantTonChange
		if err := tx.QueryRowCtx(ctx, &c, "SELECT * FROM merchant_ton_change WHERE quote_idx=? FOR UPDATE", idx); err != nil {
			return err
		}
		var f model.MerchantTonChangeFailure
		if err := tx.QueryRowCtx(ctx, &f, "SELECT * FROM merchant_ton_change_failure WHERE quote_idx=? AND body_hash=? FOR UPDATE", idx, hash); err != nil {
			return err
		}
		if f.Decision != "" {
			if f.Decision == decision && f.Reason == reason {
				return nil
			}
			return errors.New("different TON return fee decision already recorded")
		}
		if c.BodyHash != hash || c.FailureState != tonChangeAwaitingReview || c.ReceiveHash.Valid || (f.PlatformShortfall != 0 && decision != TonGasPlatformFault) {
			return errors.New("decision conflicts with finalized return or platform shortfall")
		}
		var grant model.MerchantTonFeeQuote
		if err := tx.QueryRowCtx(ctx, &grant, "SELECT * FROM merchant_ton_fee_quote WHERE quote_idx=? AND accepted_at IS NOT NULL", idx); err != nil {
			return err
		}
		q, err := merchantReturnTerms(ctx, tx, &grant)
		if err != nil {
			return err
		}
		b, err := merchantReturnBudget(q, &grant)
		if err != nil {
			return err
		}
		used := c.UsedFailureNano
		if used < 0 || used >= b.nano {
			return errors.New("invalid prior return costs")
		}
		if decision == TonGasOrdinaryFailure {
			used += min(f.FeeNano-f.StorageNano, b.nano-used)
		}
		state := tonChangeRetryReady
		var charge decimal.NullDecimal
		if used == b.nano {
			v, err := s.settleMerchantReturnBudget(ctx, tx, &grant, b, used)
			if err != nil {
				return err
			}
			state, charge = tonChangeBudgetExhausted, decimal.NewNullDecimal(v)
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE merchant_ton_change_failure SET decision=?,reason=?,reviewed_at=UTC_TIMESTAMP(3) WHERE body_hash=?", decision, reason, hash); err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE merchant_ton_change SET failure_state=?,used_failure_nano=?,charged_usd=? WHERE quote_idx=?", state, used, charge, idx)
		return err
	})
}
