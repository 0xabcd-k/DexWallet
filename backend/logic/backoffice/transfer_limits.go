package backoffice

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	model "github.com/0xabcd-k/DexWallet/backend/model/transfer"
	usermodel "github.com/0xabcd-k/DexWallet/backend/model/user"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	ActionCreateLimitPlan       = "create_limit_plan"
	ActionAssignLimitPlan       = "assign_limit_plan"
	LimitPlan             Realm = "limit_plan"
)

func planSnapshot(p *model.TransferLimitPlan) string {
	b, _ := json.Marshal(map[string]any{"id": p.Id, "name": p.Name, "min": p.MinAmount.StringFixed(2), "max": p.MaxAmount.StringFixed(2), "daily": p.DailyOutgoingLimit.StringFixed(2)})
	return string(b)
}

type LimitPlanPage struct {
	Plans       []model.TransferLimitPlan
	DefaultPlan *model.TransferLimitPlan
	HasMore     bool
}

func (s *Service) limitPlan(ctx context.Context, id int64) (*model.TransferLimitPlan, error) {
	p, err := model.NewTransferLimitPlanModel(s.store.conn).FindOne(ctx, id)
	if errors.Is(err, model.ErrNotFound) {
		return nil, apperror.New(apperror.NotFound, err)
	}
	if err != nil {
		return nil, err
	}
	if err := transfer.ValidatePlan(p); err != nil {
		return nil, err
	}
	return p, nil
}

func (s *Service) LimitPlans(ctx context.Context, a Actor, page int64) (*LimitPlanPage, error) {
	if page < 1 || page > 1000000 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	if _, err := s.check(ctx, s.store, a, true, false); err != nil {
		return nil, err
	}
	defaultPlan, err := s.limitPlan(ctx, s.users.DefaultLimitPlanID())
	if err != nil {
		return nil, err
	}
	result := &LimitPlanPage{DefaultPlan: defaultPlan}
	err = s.store.conn.QueryRowsCtx(ctx, &result.Plans, "SELECT * FROM transfer_limit_plan ORDER BY id DESC LIMIT ? OFFSET ?", PageSize+1, (page-1)*PageSize)
	if err != nil {
		return nil, err
	}
	if len(result.Plans) > PageSize {
		result.Plans, result.HasMore = result.Plans[:PageSize], true
	}
	return result, nil
}

type LimitPlanPreview struct {
	BasePlan      *model.TransferLimitPlan
	BaseUserCount int64
	Candidate     model.TransferLimitPlan
}

func (s *Service) PreviewLimitPlan(ctx context.Context, a Actor, baseID int64, draft model.TransferLimitPlan) (*LimitPlanPreview, error) {
	if _, err := s.check(ctx, s.store, a, true, false); err != nil {
		return nil, err
	}
	draft.Name = strings.TrimSpace(draft.Name)
	if err := transfer.ValidatePlan(&draft); err != nil {
		return nil, err
	}
	base, err := s.limitPlan(ctx, baseID)
	if err != nil {
		return nil, err
	}
	result := &LimitPlanPreview{BasePlan: base, Candidate: draft}
	if err := s.store.conn.QueryRowCtx(ctx, &result.BaseUserCount, "SELECT COUNT(*) FROM user WHERE transfer_limit_plan_id=?", baseID); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Service) CreateLimitPlan(ctx context.Context, a Actor, p model.TransferLimitPlan) (*model.TransferLimitPlan, error) {
	p.Name = strings.TrimSpace(p.Name)
	if a.Realm != Admin || !transfer.ValidRequestKey(p.RequestKey) {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	if err := transfer.ValidatePlan(&p); err != nil {
		return nil, err
	}
	p.CreatorId = a.ID
	var result *model.TransferLimitPlan
	var target Account
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, err := s.check(ctx, m, a, true, true); err != nil {
			return err
		}
		plans := model.NewTransferLimitPlanModel(m.conn)
		original, err := plans.FindOneByCreatorIdRequestKey(ctx, a.ID, p.RequestKey)
		if err == nil {
			target.Id = original.Id
			if original.Name != p.Name || !original.MinAmount.Equal(p.MinAmount) || !original.MaxAmount.Equal(p.MaxAmount) || !original.DailyOutgoingLimit.Equal(p.DailyOutgoingLimit) {
				return apperror.New(apperror.Conflict, nil)
			}
			result = original
			return nil
		}
		if !errors.Is(err, model.ErrNotFound) {
			return err
		}
		inserted, err := plans.Insert(ctx, &p)
		if err != nil {
			return err
		}
		p.Id, err = inserted.LastInsertId()
		if err != nil {
			return err
		}
		target.Id = p.Id
		result = &p
		return s.audit(ctx, m, a, ActionCreateLimitPlan, LimitPlan, &Account{Id: p.Id}, "", planSnapshot(&p), "", ResultSuccess)
	})
	if err != nil {
		return nil, s.failure(ctx, a, ActionCreateLimitPlan, LimitPlan, &target, "", err)
	}
	return result, nil
}
func (s *Service) UserLimitPolicy(ctx context.Context, a Actor, id int64) (*transfer.Policy, error) {
	var p *transfer.Policy
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, err := s.check(ctx, m, a, true, true); err != nil {
			return err
		}
		u, err := usermodel.NewUserModel(m.conn).FindForUpdate(ctx, id)
		if errors.Is(err, sqlx.ErrNotFound) {
			return apperror.New(apperror.NotFound, err)
		}
		if err != nil {
			return err
		}
		p, _, err = transfer.ReadPolicy(ctx, m.conn, u)
		return err
	})
	return p, err
}

type UserLimitPlanPreview struct {
	Current                             *transfer.Policy
	Proposed                            *model.TransferLimitPlan
	RemainingAfter, MaxBefore, MaxAfter string
}

func (s *Service) PreviewUserLimitPlan(ctx context.Context, a Actor, id, planID int64) (*UserLimitPlanPreview, error) {
	current, err := s.UserLimitPolicy(ctx, a, id)
	if err != nil {
		return nil, err
	}
	// Plans are immutable. Reuse the recorded usage without changing the user.
	next, err := s.limitPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	remaining := transfer.RemainingFor(next, current.Used)
	return &UserLimitPlanPreview{
		Current: current, Proposed: next, RemainingAfter: remaining.StringFixed(2),
		MaxBefore: transfer.MaxWithinLimits(current.Plan, current.Remaining).StringFixed(2),
		MaxAfter:  transfer.MaxWithinLimits(next, remaining).StringFixed(2),
	}, nil
}

type LimitPlanUsage struct {
	UsedToday string
	ResetAt   time.Time
}

func (s *Service) AssignLimitPlan(ctx context.Context, a Actor, id, planID, expectedID int64, reason string, preview *LimitPlanUsage) (*transfer.Policy, error) {
	if !reasonOK(reason) || planID <= 0 || expectedID <= 0 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	var p *transfer.Policy
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, err := s.check(ctx, m, a, true, true); err != nil {
			return err
		}
		u, old, err := s.users.AssignLimitPlanInSession(ctx, tx, id, planID, expectedID)
		if errors.Is(err, sqlx.ErrNotFound) {
			return apperror.New(apperror.NotFound, err)
		}
		if err != nil {
			return err
		}
		p, _, err = transfer.ReadPolicy(ctx, m.conn, u)
		if err != nil {
			return err
		}
		if old == planID {
			return nil
		}
		// A replay of the applied assignment above stays successful. A new
		// change must still match the reviewed day and usage under the user lock.
		if preview != nil && (!preview.ResetAt.Equal(p.ResetAt) || preview.UsedToday != p.Used.StringFixed(2)) {
			return apperror.New(apperror.Conflict, nil)
		}
		before, err := model.NewTransferLimitPlanModel(m.conn).FindOne(ctx, old)
		if err != nil {
			return err
		}
		return s.audit(ctx, m, a, ActionAssignLimitPlan, Product, &Account{Id: id}, planSnapshot(before), planSnapshot(p.Plan), reason, ResultSuccess)
	})
	if err != nil {
		return nil, s.failure(ctx, a, ActionAssignLimitPlan, Product, &Account{Id: id}, reason, err)
	}
	return p, nil
}
