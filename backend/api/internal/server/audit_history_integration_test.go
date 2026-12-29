//go:build integration

package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
)

func checkAuditHistory(t *testing.T, db *sql.DB, call func(string, string, string, any, int, string) (http.Header, json.RawMessage), admin, adminIdx, userIdx string) {
	t.Helper()
	const path = "/v1/admin/audits?"
	read := func(query string) types.BackofficeAuditData {
		t.Helper()
		_, raw := call("GET", path+query, admin, nil, 200, "OK")
		var data types.BackofficeAuditData
		if err := json.Unmarshal(raw, &data); err != nil || data.Items == nil {
			t.Fatal("audit response", err)
		}
		return data
	}
	for _, query := range []string{"actorIdx=" + adminIdx, "targetIdx=" + userIdx, "targetRealm=bogus", "actorRealm=user", "actorRealm=super&actorIdx=" + adminIdx, "targetRealm=user&targetIdx=invalid", "result=bad", "fromDate=2026-02-29", "fromDate=2026-08-02&toDate=2026-08-01", "throughId=-1", "action=login%25", "traceId=" + strings.Repeat("a", 65), "mode=export&page=2"} {
		call("GET", path+query, admin, nil, 400, "INVALID_ARGUMENT")
	}
	query := "actorRealm=admin&actorIdx=" + adminIdx + "&targetRealm=user&targetIdx=" + userIdx + "&action=assign_limit_plan"
	assigned := read(query)
	if len(assigned.Items) != 3 || assigned.Items[1].Result != "failure" || assigned.Items[1].AfterValue != "" {
		t.Fatal("expected two transitions, one failed attempt and no duplicate", assigned)
	}
	first := assigned.Items[2]
	if first.ActorIdx != adminIdx || first.TargetIdx != userIdx || first.Reason != "reviewed test allocation" || first.TraceId == "" ||
		!strings.Contains(first.AfterValue, "Reviewed plan") || !strings.Contains(first.BeforeValue, `"idx":`) || strings.Contains(first.AfterValue, `"id":`) {
		t.Fatal("assignment evidence", first)
	}
	one := read(query + "&result=success&mode=export&traceId=" + first.TraceId)
	if len(one.Items) != 1 || one.Items[0] != first || len(read(query+"&result=failure&traceId="+first.TraceId).Items) != 0 {
		t.Fatal("export and trace scope", one)
	}

	// Place the first and last matching rows on UTC day boundaries.
	_, err := db.Exec(`INSERT INTO backoffice_audit(actor_realm,action,target_realm,result,trace_id,created_at)
        WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < ?)
        SELECT 'super','change_status','admin','unknown',CONCAT('batch-',n),
        IF(n=1,'2026-08-01 00:00:00.000000','2026-08-01 23:59:59.999999') FROM seq`, backoffice.AuditExportLimit)
	if err != nil {
		t.Fatal(err)
	}
	const dates = "actorRealm=super&result=unknown&fromDate=2026-08-01&toDate=2026-08-01"
	page := read(dates)
	if !page.HasMore || len(page.Items) != backoffice.PageSize || page.Items[0].ActorIdx != "" {
		t.Fatal("audit page", len(page.Items))
	}
	through := fmt.Sprintf("&throughId=%d", page.Items[0].Id)
	_, err = db.Exec(`INSERT INTO backoffice_audit(actor_realm,action,target_realm,result,created_at) VALUES
        ('super','change_status','admin','unknown','2026-08-01 18:00:00'),
        ('super','change_status','admin','unknown','2026-07-31 23:59:59.999999'),
        ('super','change_status','admin','unknown','2026-08-02 00:00:00')`)
	if err != nil {
		t.Fatal(err)
	}
	next := read(dates + through + "&page=2")
	all := read(dates + through + "&mode=export")
	if all.State != "ready" || all.HasMore || len(all.Items) != backoffice.AuditExportLimit || len(next.Items) != backoffice.PageSize ||
		next.Items[0] != all.Items[backoffice.PageSize] || next.Items[0].Id >= page.Items[len(page.Items)-1].Id {
		t.Fatal("audit page changed after inserts", all.State, len(all.Items), len(next.Items))
	}
	if bulk := read(dates + "&mode=export"); bulk.State != "too_many" || bulk.Limit != backoffice.AuditExportLimit || len(bulk.Items) != 0 {
		t.Fatal("partial export", bulk.State, len(bulk.Items))
	}
	last := read(dates + through + fmt.Sprintf("&page=%d", backoffice.AuditExportLimit/backoffice.PageSize))
	if last.HasMore || len(last.Items) != backoffice.PageSize || last.Items[len(last.Items)-1].TraceId != "batch-1" {
		t.Fatal("unexpected final page", last.HasMore, len(last.Items))
	}
}
