// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type BackofficeAuditsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewBackofficeAuditsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *BackofficeAuditsLogic {
	return &BackofficeAuditsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *BackofficeAuditsLogic) BackofficeAudits(req *types.BackofficeAuditRequest) (resp *types.BackofficeAuditResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	result, err := l.svcCtx.Backoffice.Audits(l.ctx, a.Actor, domain.AuditFilter{
		Mode: req.Mode, Page: req.Page, ThroughID: req.ThroughId, FromDate: req.FromDate, ToDate: req.ToDate,
		ActorRealm: domain.Realm(req.ActorRealm), ActorIdx: req.ActorIdx,
		TargetRealm: domain.Realm(req.TargetRealm), TargetIdx: req.TargetIdx,
		Action: req.Action, Result: req.Result, TraceID: req.TraceId,
	})
	if err != nil {
		return nil, err
	}
	items := make([]types.BackofficeAuditItem, 0, len(result.Items))
	for _, row := range result.Items {
		actor, err := l.svcCtx.Backoffice.Idx(domain.Realm(row.ActorRealm), row.ActorId)
		if err != nil {
			return nil, err
		}
		target, err := l.svcCtx.Backoffice.Idx(domain.Realm(row.TargetRealm), row.TargetId)
		if err != nil {
			return nil, err
		}
		// Limit and draw snapshots predate external idx fields. Project them
		// for both screen and export without rewriting the recorded evidence.
		switch row.Action {
		case domain.ActionCreateLimitPlan, domain.ActionAssignLimitPlan:
			row.BeforeValue, err = l.limitSnapshot(row.BeforeValue)
			if err != nil {
				return nil, err
			}
			row.AfterValue, err = l.limitSnapshot(row.AfterValue)
			if err != nil {
				return nil, err
			}
		case domain.ActionDrawControl:
			if revision, _, ok := strings.Cut(row.AfterValue, ",version="); ok {
				row.AfterValue = revision + ",versionIdx=" + target
			}
		}
		items = append(items, types.BackofficeAuditItem{Id: row.Id, ActorRealm: row.ActorRealm, ActorIdx: actor, Action: row.Action, TargetRealm: row.TargetRealm, TargetIdx: target, TargetEmail: row.TargetEmail, BeforeValue: row.BeforeValue, AfterValue: row.AfterValue, Reason: row.Reason, Result: row.Result, TraceId: row.TraceId, CreatedAt: row.CreatedAt.Unix()})
	}
	return &types.BackofficeAuditResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.BackofficeAuditData{
		State: result.State, Limit: result.Limit, HasMore: result.HasMore, Items: items,
	}}, nil
}

func (l *BackofficeAuditsLogic) limitSnapshot(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	var plan struct {
		ID    int64  `json:"id,omitempty"`
		Idx   string `json:"idx"`
		Name  string `json:"name"`
		Min   string `json:"min"`
		Max   string `json:"max"`
		Daily string `json:"daily"`
	}
	if err := json.Unmarshal([]byte(raw), &plan); err != nil {
		return "", err
	}
	idx, err := l.svcCtx.Backoffice.Idx(domain.LimitPlan, plan.ID)
	if err != nil {
		return "", err
	}
	plan.ID, plan.Idx = 0, idx
	data, err := json.Marshal(plan)
	return string(data), err
}
