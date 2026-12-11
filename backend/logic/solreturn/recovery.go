package solreturn

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	Pending       = "pending"
	Delivered     = "delivered"
	FinalFailure  = "failed"
	ExpiredUnpaid = "absent"
	NoFee         = "none"
)

type Attempt = bm.MerchantSolReturnAttempt

// The outgoing signature is required separately from the incoming event. A stale
// operator command may recover its own decision, but cannot advance a later attempt.
func (s *Service) Attempt(ctx context.Context, k Key, signature string) (Case, Attempt, error) {
	r, err := s.Find(ctx, k)
	if err != nil {
		return Case{}, Attempt{}, err
	}
	var a Attempt
	err = s.conn.QueryRowCtx(ctx, &a, `SELECT a.* FROM merchant_sol_return_attempt a JOIN solana_payout p ON p.id=a.payout_id
 WHERE a.return_id=? AND p.signature=?`, r.Id, signature)
	if err == nil && r.ReturnedAt.Valid && a.PayoutId == r.PayoutId.Int64 {
		// Successful delivery and its actual fee are recorded atomically on the case.
		a.Outcome = Delivered
		a.NetworkFee = r.PaidFeeLamports.Int64
	}
	return r, a, err
}

func retirePayout(ctx context.Context, tx sqlx.Session, id int64, note string) error {
	res, err := tx.ExecCtx(ctx, `UPDATE solana_payout SET state=?,recovery_state=?,recovery_checked_at=UTC_TIMESTAMP(6),recovery_lease_until=NULL,recovery_error=?
    WHERE id=? AND state IN (?,?)`, chainsend.SolanaFailed, chainsend.RecoveryFailed, note, id, chainsend.Signed, chainsend.Submitted)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return conflict("refund payout already has a different terminal result")
	}
	return err
}

func (s *Service) saveFailure(ctx context.Context, r Case, proof *chainreceipt.SolanaPayoutFailure) error {
	f := proof.Facts()
	if f.Signature != r.PayoutSignature.String || f.Fee == 0 || f.Fee > math.MaxInt64 {
		return conflict("invalid refund failure proof")
	}
	return s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		a, err := lockedAttempt(ctx, tx, r)
		if err != nil {
			return err
		}
		if a.Outcome == FinalFailure && a.NetworkFee == int64(f.Fee) {
			return nil
		}
		if a.Outcome != Pending {
			return conflict("conflicting refund history")
		}
		if err = retirePayout(ctx, tx, a.PayoutId, fmt.Sprintf("Finalized failed return at slot %d; fee %d lamports", f.Slot, f.Fee)); err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE merchant_sol_return_attempt SET outcome=?,failure_json=?,network_fee=? WHERE payout_id=?", FinalFailure, proof.EvidenceJSON(), f.Fee, a.PayoutId)
		return err
	})
}

func lockedAttempt(ctx context.Context, tx sqlx.Session, r Case) (Attempt, error) {
	var a Attempt
	// Acquire the business row before its attempt, including at the end of a slow archive read.
	var active int64
	err := tx.QueryRowCtx(ctx, &active, "SELECT payout_id FROM merchant_combined_sol_return WHERE id=? AND returned_at IS NULL FOR UPDATE", r.Id)
	if err != nil {
		return a, err
	}
	if active != r.PayoutId.Int64 {
		return a, conflict("active refund signature changed")
	}
	err = tx.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_sol_return_attempt WHERE payout_id=? AND return_id=? FOR UPDATE", active, r.Id)
	return a, err
}

// Check reads finalized evidence without broadcasting. A completed receipt follows
// the ordinary settlement path. Every committed absence page is resumable.
func (s *Service) Check(ctx context.Context, chain *chainassets.Service, k Key, signature string, legacySlot int64) (Case, Attempt, error) {
	r, a, err := s.Attempt(ctx, k, signature)
	if err != nil || r.ReturnedAt.Valid || a.Outcome != Pending {
		return r, a, err
	}
	if a.PayoutId != r.PayoutId.Int64 {
		return r, a, conflict("refund attempt is no longer active")
	}
	q, err := r.origin()
	if err != nil {
		return r, a, err
	}
	p, err := s.currentPayout(ctx, r, q.FeePayer)
	if err != nil {
		return r, a, err
	}
	receipts := chainreceipt.New(s.conn, s.tx, chain)
	send, err := chainsend.NewSolana(s.conn, p.Sender, chain, receipts)
	if err != nil {
		return r, a, err
	}
	if err = send.ValidateSignedPayout(p); err != nil {
		return r, a, err
	}
	proof, err := receipts.RecordSolanaPayout(ctx, chainreceipt.Request{Network: chainassets.SolanaDevnet, Signature: signature, AssetID: p.AssetId, Recipient: p.Recipient, Atoms: p.Lamports}, p.Sender, p.Blockhash)
	var failure *chainreceipt.SolanaPayoutFailure
	switch {
	case err == nil:
		_, err = s.settleConfirmed(ctx, k, r, proof.Receipt)
	case errors.As(err, &failure):
		err = s.saveFailure(ctx, r, failure)
	case errors.Is(err, chainreceipt.ErrSolanaSignatureAbsent):
		start := a.BlockhashSlot
		if start == 0 {
			start = legacySlot
		}
		if start <= 0 || (legacySlot != 0 && legacySlot != start) {
			return r, a, conflict("verified original blockhash slot required")
		}
		var prior chainassets.SolExpiryScan
		if a.ScanJson.Valid {
			if err = json.Unmarshal([]byte(a.ScanJson.String), &prior); err != nil {
				return r, a, err
			}
		}
		next, e := chain.ScanCombinedSolExpiry(ctx, signature, p.Blockhash, start, p.LastValidHeight, prior)
		if e != nil {
			return r, a, e
		}
		raw, e := json.Marshal(next)
		if e != nil {
			return r, a, e
		}
		err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
			locked, e := lockedAttempt(ctx, tx, r)
			if e != nil {
				return e
			}
			if locked.Outcome != Pending || locked.ScanJson != a.ScanJson {
				return nil
			}
			state := Pending
			if next.Complete() {
				state = ExpiredUnpaid
				if e = retirePayout(ctx, tx, p.Id, "Finalized block history proves original refund expired unpaid"); e != nil {
					return e
				}
			}
			_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_return_attempt SET blockhash_slot=?,scan_json=?,outcome=? WHERE payout_id=?", start, string(raw), state, p.Id)
			return e
		})
	}
	if err != nil {
		return r, a, err
	}
	return s.Attempt(ctx, k, signature)
}

type RetryDecision struct{ Bearer, Operator, Reason string }

func (d RetryDecision) matches(a Attempt) bool {
	return d.Operator == a.OperatorName && d.Reason == a.DecisionReason && d.Bearer == a.FeeBearer
}

// Book the verified cost attribution even if the remaining authorized budget
// cannot fund another transfer. Settlement uses the original hold and rate.
func (s *Service) Assess(ctx context.Context, k Key, signature string, d RetryDecision) (Case, Attempt, error) {
	d.Operator = strings.TrimSpace(d.Operator)
	d.Reason = strings.TrimSpace(d.Reason)
	r, a, err := s.Attempt(ctx, k, signature)
	if err != nil {
		return r, a, err
	}
	if d.Operator == "" || d.Reason == "" || utf8.RuneCountInString(d.Operator) > 96 || utf8.RuneCountInString(d.Reason) > 512 {
		return r, a, conflict("named reviewer and supporting evidence required")
	}
	if a.OperatorName != "" {
		if !d.matches(a) {
			return r, a, conflict("a different refund decision was already recorded")
		}
		return r, a, nil
	}
	if r.ReturnedAt.Valid || r.PayoutId.Int64 != a.PayoutId {
		return r, a, conflict("refund already settled or replaced")
	}
	switch a.Outcome {
	case ExpiredUnpaid:
		if d.Bearer != NoFee {
			return r, a, conflict("no network fee for an unexecuted refund")
		}
	case FinalFailure:
		if d.Bearer != bm.CombinedReturnPlatform && !(d.Bearer == bm.CombinedReturnPayer && r.Responsibility == bm.CombinedReturnPayer && r.AuthorizedAt.Valid && r.FeeRule == Cumulative) {
			return r, a, conflict("failed refund lacks applicable fee authorization")
		}
	default:
		return r, a, conflict("original refund still lacks final nonpayment proof")
	}
	res, err := s.conn.ExecCtx(ctx, "UPDATE merchant_sol_return_attempt SET fee_bearer=?,operator_name=?,decision_reason=? WHERE payout_id=? AND outcome=? AND operator_name=''", d.Bearer, d.Operator, d.Reason, a.PayoutId, a.Outcome)
	if err != nil {
		return r, a, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return r, a, err
	}
	r, a, err = s.Attempt(ctx, k, signature)
	if err == nil && n == 0 && !d.matches(a) {
		err = conflict("concurrent refund review differs")
	}
	return r, a, err
}

func (s *Service) Retry(ctx context.Context, chain *chainassets.Service, k Key, signature string, decision RetryDecision, private ed25519.PrivateKey, maxFee int64) (Case, error) {
	r, a, err := s.Assess(ctx, k, signature, decision)
	if err != nil || a.ReplacementId.Valid {
		return r, err
	}
	q, err := r.origin()
	if err != nil {
		return r, err
	}
	if err = checkSigner(private, q.FeePayer); err != nil {
		return r, err
	}
	plan, err := chain.SolReturnTransfer(ctx, q.FeePayer, r.Source, r.Atoms)
	if err != nil {
		return r, err
	}
	if base58.Encode(ed25519.Sign(private, plan.Message)) == signature {
		return r, conflict("replacement requires a fresh blockhash")
	}
	if plan.Fee > maxFee || (r.Responsibility == bm.CombinedReturnPayer && (!r.AuthorizedAt.Valid || plan.Fee > r.FeeCapLamports.Int64-r.PriorPayerFee)) {
		return r, conflict("replacement exceeds original fee funding")
	}
	send, err := chainsend.NewSolana(s.conn, q.FeePayer, chain, chainreceipt.New(s.conn, s.tx, chain))
	if err != nil {
		return r, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		active, e := find(ctx, sqlx.NewSqlConnFromSession(tx), k, 0, "", true)
		if e != nil {
			return e
		}
		var previous Attempt
		if e = tx.QueryRowCtx(ctx, &previous, "SELECT * FROM merchant_sol_return_attempt WHERE payout_id=? AND return_id=? FOR UPDATE", a.PayoutId, r.Id); e != nil {
			return e
		}
		if previous.ReplacementId.Valid {
			return nil
		}
		if previous.OperatorName != a.OperatorName || previous.DecisionReason != a.DecisionReason || previous.FeeBearer != a.FeeBearer {
			return conflict("refund fee decision changed")
		}
		if active.Responsibility == bm.CombinedReturnPayer && plan.Fee > active.FeeCapLamports.Int64-active.PriorPayerFee {
			return conflict("replacement exceeds remaining refund budget")
		}

		if active.PayoutId != r.PayoutId || active.ReturnedAt.Valid || previous.Outcome != a.Outcome {
			return conflict("refund changed during retry")
		}
		if r.Responsibility == bm.CombinedReturnPayer && (!active.AuthorizedAt.Valid || !active.FeeCapUsd.Valid || active.FeeCapUsd.Decimal.IsPositive() != active.FeeHoldId.Valid) {
			return conflict("missing original refund fee reserve")
		}
		id, e := insertAttempt(ctx, tx, send, r, previous.PayoutId, plan, private)
		if e != nil {
			return e
		}
		if _, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_return_attempt SET replacement_id=? WHERE payout_id=?", id, previous.PayoutId); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_combined_sol_return SET payout_id=? WHERE id=?", id, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, k)
}
