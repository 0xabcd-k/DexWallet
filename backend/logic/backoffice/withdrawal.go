package backoffice

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const Withdrawal Realm = "withdrawal"
const ActionReviewWithdrawal = "review_withdrawal"
const ActionSettleWithdrawalFailure = "settle_withdrawal_failure"

func (s *Service) WithdrawalQueue(ctx context.Context, a Actor, w *withdrawal.Service, before, limit int64, focusIdx string) ([]model.UsdWithdrawal, int64, error) {
	if a.Realm != Admin {
		return nil, 0, apperror.New(apperror.PermissionDenied, nil)
	}
	if _, err := s.check(ctx, s.store, a, true, false); err != nil {
		return nil, 0, err
	}
	if focusIdx != "" {
		id, err := s.Decode(Withdrawal, focusIdx)
		if err != nil || id <= 0 || before != 0 {
			return nil, 0, apperror.New(apperror.InvalidArgument, err)
		}
		var rows []model.UsdWithdrawal
		err = s.store.conn.QueryRowsCtx(ctx, &rows, "SELECT * FROM usd_withdrawal WHERE id=? AND status IN (?,?)", id, withdrawal.PendingReview, withdrawal.FailureReview)
		return rows, 0, err
	}
	return w.Page(ctx, 0, before, limit)
}
func (s *Service) ReviewWithdrawal(ctx context.Context, a Actor, w *withdrawal.Service, id int64, decision, reason string) (*model.UsdWithdrawal, error) {
	if a.Realm != Admin {
		return nil, apperror.New(apperror.PermissionDenied, nil)
	}
	var row *model.UsdWithdrawal
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, err := s.check(ctx, m, a, true, true); err != nil {
			return err
		}
		var changed bool
		var err error
		row, changed, err = w.ReviewInSession(ctx, tx, id, a.ID, decision, reason)
		if err != nil || !changed {
			return err
		}
		action, before, after, auditReason := ActionReviewWithdrawal, withdrawal.PendingReview, row.Status, row.ReviewReason
		if decision == withdrawal.OrdinaryFailure || decision == withdrawal.PlatformFault {
			action, before, after, auditReason = ActionSettleWithdrawalFailure, withdrawal.FailureReview, row.FailureDecision, row.FailureReason
		}
		return s.audit(ctx, m, a, action, Withdrawal, &Account{Id: id}, before, after, auditReason, ResultSuccess)
	})
	return row, err
}
