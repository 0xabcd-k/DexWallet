package backoffice

import (
	"context"
	"errors"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type MoveDecision struct{ Idx, ExpectedState, Decision, Reason string }

// A cancellation never erases the original reviewer. The applicant may only
// withdraw an unsigned, unexported request at the revision they saw.
func (d MoveDecision) transition(r TreasuryMove, actor int64) (string, bool, error) {
	var next string
	switch d.Decision {
	case MoveCancel:
		if actor != r.ApplicantId {
			return "", false, apperror.New(apperror.PermissionDenied, nil)
		}
		next = MoveCancelled
		previous := MovePending
		if r.ReviewerId != 0 {
			previous = MoveApproved
		}
		if r.State == next && d.ExpectedState == previous && d.Reason == r.CancelReason {
			return next, true, nil
		}
	case MoveApprove, MoveReject:
		if actor == r.ApplicantId {
			return "", false, apperror.New(apperror.PermissionDenied, nil)
		}
		if d.ExpectedState != MovePending {
			return "", false, apperror.New(apperror.Conflict, nil)
		}
		next = MoveApproved
		if d.Decision == MoveReject {
			next = MoveRejected
		}
		if r.State == next && r.ReviewerId == actor && r.ReviewReason == d.Reason {
			return next, true, nil
		}
	default:
		return "", false, apperror.New(apperror.InvalidArgument, nil)
	}
	if r.State != d.ExpectedState || (r.State != MovePending && r.State != MoveApproved) {
		return "", false, apperror.New(apperror.Conflict, nil)
	}
	return next, false, nil
}

func (s *Service) ReviewTreasuryMove(ctx context.Context, a Actor, d MoveDecision, wallets []TreasuryAddress, node MoveEstimator) (TreasuryMove, error) {
	if err := s.authorizeMove(ctx, a); err != nil {
		return TreasuryMove{}, err
	}
	d.Reason = strings.TrimSpace(d.Reason)
	id, err := s.Decode(TreasuryMoveRealm, d.Idx)
	if err != nil || !reasonOK(d.Reason) {
		return TreasuryMove{}, apperror.New(apperror.InvalidArgument, err)
	}
	rows := model.NewTreasuryMoveModel(s.store.conn)
	original, err := rows.FindOne(ctx, id)
	if errors.Is(err, model.ErrNotFound) {
		return TreasuryMove{}, apperror.New(apperror.InvalidArgument, err)
	}
	if err != nil {
		return TreasuryMove{}, err
	}
	next, replay, err := d.transition(*original, a.ID)
	if err != nil {
		return TreasuryMove{}, err
	}
	if replay {
		return *original, nil
	}
	if next == MoveApproved {
		checked := *original
		e := s.estimateMove(ctx, &checked, wallets, node)
		if e != nil {
			return TreasuryMove{}, e
		}
		if checked.FeeLamports != original.FeeLamports || checked.FundingLamports != original.FundingLamports || checked.FeeWei != original.FeeWei {
			return TreasuryMove{}, apperror.New(apperror.Conflict, errors.New("network fee or associated account funding changed"))
		}
	}
	action := "treasury_move_" + d.Decision
	var result TreasuryMove
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, a, true, true); e != nil {
			return e
		}
		var r TreasuryMove
		if e := tx.QueryRowCtx(ctx, &r, "SELECT * FROM treasury_move WHERE id=? FOR UPDATE", id); e != nil {
			return e
		}
		_, done, e := d.transition(r, a.ID)
		if e != nil {
			return e
		}
		if done {
			result = r
			return nil
		}
		if next == MoveApproved {
			// Terms are immutable. Recheck source occupancy after the RPCs.
			if e = m.checkMoveRoute(ctx, r, wallets); e != nil {
				return e
			}
		}
		if next == MoveCancelled {
			_, e = tx.ExecCtx(ctx, "UPDATE treasury_move SET state=?,active_sender=NULL,cancel_reason=? WHERE id=?", next, d.Reason, id)
		} else {
			var active any
			if next == MoveApproved {
				active = r.Sender
			}
			_, e = tx.ExecCtx(ctx, "UPDATE treasury_move SET state=?,active_sender=?,reviewer_id=?,review_reason=?,reviewed_at=UTC_TIMESTAMP(6) WHERE id=?", next, active, a.ID, d.Reason, id)
		}
		if e != nil {
			return e
		}
		if e = s.audit(ctx, m, a, action, TreasuryMoveRealm, &Account{Id: id}, r.State, next, d.Reason, ResultSuccess); e != nil {
			return e
		}
		return tx.QueryRowCtx(ctx, &result, "SELECT * FROM treasury_move WHERE id=?", id)
	})
	if err != nil {
		return TreasuryMove{}, s.failure(ctx, a, action, TreasuryMoveRealm, &Account{Id: id}, d.Reason, err)
	}
	return result, nil
}
