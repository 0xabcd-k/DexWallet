package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	userlogic "github.com/0xabcd-k/DexWallet/backend/logic/user"
	usermodel "github.com/0xabcd-k/DexWallet/backend/model/user"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	ActionTransactionRestriction = "transaction_restriction"
	LookupUserIdx                = "idx"
	LookupEmail                  = "email"
	LookupTelegram               = "telegram"
)

type ManagedProfile struct {
	Restrictions        int64           `db:"transaction_restrictions"`
	RestrictionRevision int64           `db:"restriction_revision"`
	ID                  int64           `db:"id"`
	Nickname            string          `db:"nickname"`
	Status              string          `db:"status"`
	CreatedAt           time.Time       `db:"created_at"`
	Email               string          `db:"email"`
	TelegramID          string          `db:"telegram_id"`
	TelegramUsername    string          `db:"telegram_username"`
	RestrictedUntil     sql.NullTime    `db:"restricted_until"`
	ProProgress         decimal.Decimal `db:"pro_progress"`
	ProUnlockedAt       sql.NullTime    `db:"pro_unlocked_at"`
	ParentID            int64           `db:"parent_id"`
	DirectReferrals     int64           `db:"direct_referrals"`
	CompletedTasks      int64           `db:"completed_tasks"`
}

// Use the same read for the search predicate and the displayed bindings.
// A detached or reassigned identity must never resolve through binding history.
const managedProfileSQL = `SELECT u.id, u.status, u.nickname, u.created_at, u.transaction_restrictions, u.restriction_revision,
    COALESCE(e.email_address,'') AS email,
    COALESCE(CAST(g.telegram_user_id AS CHAR),'') AS telegram_id, COALESCE(g.username,'') AS telegram_username,
    IF(u.payment_restricted_until>UTC_TIMESTAMP(6),u.payment_restricted_until,NULL) AS restricted_until,
    COALESCE(r.pro_progress,0) AS pro_progress, r.pro_unlocked_at,
    COALESCE(p.parent_user_id,0) AS parent_id,
    (SELECT COUNT(*) FROM user_referral c WHERE c.parent_user_id=u.id) AS direct_referrals,
    (SELECT COUNT(*) FROM task_completion t WHERE t.user_id=u.id) AS completed_tasks
FROM user u
LEFT JOIN email_identity e ON e.user_id=u.id
LEFT JOIN telegram_identity g ON g.user_id=u.id
LEFT JOIN user_reward_state r ON r.user_id=u.id
LEFT JOIN user_referral p ON p.user_id=u.id
WHERE `

func (s *Service) LookupProductUser(ctx context.Context, a Actor, by, value string) (ManagedProfile, error) {
	var out ManagedProfile
	if a.Realm != Admin {
		return out, apperror.New(apperror.PermissionDenied, nil)
	}
	if _, err := s.check(ctx, s.store, a, true, false); err != nil {
		return out, err
	}
	value = strings.TrimSpace(value)
	var predicate string
	var arg any
	switch by {
	case LookupUserIdx:
		id, err := s.UserIdx.Decode(value)
		if err != nil {
			return out, apperror.New(apperror.InvalidArgument, err)
		}
		predicate, arg = "u.id=?", id
	case LookupEmail:
		email, err := userlogic.NormalizeEmail(value)
		if err != nil {
			return out, apperror.New(apperror.InvalidArgument, err)
		}
		predicate, arg = "e.email_address=?", email.Address
	case LookupTelegram:
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != value {
			return out, apperror.New(apperror.InvalidArgument, err)
		}
		predicate, arg = "g.telegram_user_id=?", id
	default:
		return out, apperror.New(apperror.InvalidArgument, nil)
	}
	err := s.store.conn.QueryRowCtx(ctx, &out, managedProfileSQL+predicate, arg)
	if errors.Is(err, sqlx.ErrNotFound) {
		err = apperror.New(apperror.NotFound, err)
	}
	return out, err
}

func (s *Service) ChangeTransactionRestriction(ctx context.Context, a Actor, idx, scope, operation string, revision int64, reason string) (*usermodel.User, error) {
	if a.Realm != Admin {
		return nil, apperror.New(apperror.PermissionDenied, nil)
	}
	id, err := s.UserIdx.Decode(strings.TrimSpace(idx))
	if err != nil || !reasonOK(reason) {
		return nil, apperror.New(apperror.InvalidArgument, err)
	}
	reason = strings.TrimSpace(reason)
	target := &Account{Id: id}
	var u *usermodel.User
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, err := s.check(ctx, m, a, true, true); err != nil {
			return err
		}
		var e error
		u, e = s.users.ChangeRestrictionInSession(ctx, tx, id, scope, operation, revision)
		if errors.Is(e, sqlx.ErrNotFound) {
			return apperror.New(apperror.NotFound, e)
		}
		if e != nil {
			return e
		}
		before, after := "allowed", "restricted"
		if operation == userlogic.Restore {
			before, after = after, before
		}
		return s.audit(ctx, m, a, ActionTransactionRestriction, Product, target,
			fmt.Sprintf("%s %s v%d", scope, before, revision), fmt.Sprintf("%s %s v%d", scope, after, u.RestrictionRevision), reason, ResultSuccess)
	})
	if err != nil {
		return nil, s.failure(ctx, a, ActionTransactionRestriction, Product, target, reason, err)
	}
	return u, nil
}
