package backoffice

import (
	"context"
	"regexp"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
)

const (
	AuditPage        = "page"
	AuditExport      = "export"
	AuditExportLimit = 1000
	AuditReady       = "ready"
	AuditTooMany     = "too_many"
)

type AuditFilter struct {
	Mode, FromDate, ToDate  string
	Page, ThroughID         int64
	ActorRealm, TargetRealm Realm
	ActorIdx, TargetIdx     string
	Action, Result, TraceID string
}

type AuditResult struct {
	State   string
	Limit   int64
	HasMore bool
	Items   []model.BackofficeAudit
}

var auditAction = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

func (s *Service) Audits(ctx context.Context, a Actor, f AuditFilter) (result AuditResult, err error) {
	if _, err := s.check(ctx, s.store, a, true, false); err != nil {
		return result, err
	}
	invalid := apperror.New(apperror.InvalidArgument, nil)
	if f.Page < 1 || f.Page > 1000000 || f.ThroughID < 0 || !validDateRange(f.FromDate, f.ToDate) ||
		f.Action != "" && !auditAction.MatchString(f.Action) || len(f.TraceID) > 64 || strings.TrimSpace(f.TraceID) != f.TraceID {
		return result, invalid
	}
	switch f.Mode {
	case AuditPage:
		result.Limit = PageSize
	case AuditExport:
		if f.Page != 1 {
			return result, invalid
		}
		result.Limit = AuditExportLimit
	default:
		return result, invalid
	}
	switch f.Result {
	case "", ResultSuccess, ResultFailure, ResultUnknown:
	default:
		return result, invalid
	}
	switch f.ActorRealm {
	case "", Admin, Merchant, MerchantProfile, Super:
	default:
		return result, invalid
	}
	if f.TargetRealm != "" && f.TargetRealm != Product && s.codecs[f.TargetRealm] == nil {
		return result, invalid
	}

	var conditions []string
	var args []any
	add := func(condition string, value any) {
		conditions = append(conditions, condition)
		args = append(args, value)
	}
	// Keep newly appended records above the first page out of later pages and exports.
	if f.ThroughID > 0 {
		add("id<=?", f.ThroughID)
	}
	if f.FromDate != "" {
		add("created_at>=?", f.FromDate)
	}
	if f.ToDate != "" {
		add("created_at<=?", f.ToDate+" 23:59:59.999999")
	}
	for _, party := range []struct {
		realm       Realm
		idx, column string
	}{{f.ActorRealm, f.ActorIdx, "actor"}, {f.TargetRealm, f.TargetIdx, "target"}} {
		if party.realm != "" {
			add(party.column+"_realm=?", party.realm)
		}
		if party.idx != "" {
			id, err := s.Decode(party.realm, party.idx)
			if err != nil || id <= 0 {
				return result, invalid
			}
			add(party.column+"_id=?", id)
		}
	}
	if f.Action != "" {
		add("action=?", f.Action)
	}
	if f.Result != "" {
		add("result=?", f.Result)
	}
	if f.TraceID != "" {
		add("trace_id=?", f.TraceID)
	}
	query := "SELECT * FROM backoffice_audit"
	if len(conditions) != 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += " ORDER BY id DESC LIMIT ? OFFSET ?"
	args = append(args, result.Limit+1, (f.Page-1)*result.Limit)
	if err := s.store.conn.QueryRowsCtx(ctx, &result.Items, query, args...); err != nil {
		return result, err
	}
	result.State = AuditReady
	if int64(len(result.Items)) > result.Limit {
		if f.Mode == AuditExport {
			result.State, result.Items = AuditTooMany, nil
		} else {
			result.HasMore, result.Items = true, result.Items[:result.Limit]
		}
	}
	return result, nil
}
