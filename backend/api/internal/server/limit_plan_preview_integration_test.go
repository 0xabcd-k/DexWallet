//go:build integration

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/account"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func checkLimitPlanPreviewHTTP(t *testing.T, s *shared.ServiceContext, call func(string, string, string, any, int, string) (http.Header, json.RawMessage), admin string, recipientID int64) {
	t.Helper()
	ctx := context.Background()
	customer, err := s.Users.ResolveOrCreateVerifiedEmail(ctx, normalizedEmail(t, "limit-preview@example.com"))
	if err != nil {
		t.Fatal(err)
	}
	actor := user.Actor{UserID: customer.User.Id, AuthVersion: customer.User.AuthVersion}
	idx, err := s.UserIdx.Encode(actor.UserID)
	if err != nil {
		t.Fatal(err)
	}
	const plans = "/v1/admin/transfer-limit-plans"
	path := "/v1/admin/users/" + idx + "/transfer-limit-plan"
	read := func() types.TransferPolicyData {
		t.Helper()
		_, raw := call("GET", path, admin, nil, 200, "OK")
		var v types.TransferPolicyData
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	current := read()
	_, raw := call("GET", plans, admin, nil, 200, "OK")
	var list types.LimitPlansData
	if err := json.Unmarshal(raw, &list); err != nil || list.DefaultPlan != current.Plan || list.HasMore {
		t.Fatal("registration default", list, current.Plan, err)
	}
	counts := func() [3]int64 {
		t.Helper()
		var v [3]int64
		if err := s.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM transfer_limit_plan),
		 (SELECT COUNT(*) FROM backoffice_audit WHERE action IN ('create_limit_plan','assign_limit_plan')),
		 (SELECT COUNT(*) FROM user WHERE transfer_limit_plan_id=?)`, customer.User.TransferLimitPlanId).Scan(&v[0], &v[1], &v[2]); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := counts()
	draft := types.LimitPlanDraft{Name: "  Narrow  ", MinAmount: "1.5", MaxAmount: "2", DailyOutgoingLimit: "2"}
	for _, bad := range []types.LimitPlanDraft{
		{Name: " ", MinAmount: "1", MaxAmount: "2", DailyOutgoingLimit: "3"},
		{Name: "invalid", MinAmount: "1.001", MaxAmount: "2", DailyOutgoingLimit: "3"},
		{Name: "invalid", MinAmount: "1", MaxAmount: "2e0", DailyOutgoingLimit: "3"},
		{Name: "invalid", MinAmount: "3", MaxAmount: "2", DailyOutgoingLimit: "3"},
		{Name: "invalid", MinAmount: "1", MaxAmount: "3", DailyOutgoingLimit: "2"},
	} {
		call("POST", plans+"/preview", admin, types.PreviewLimitPlanRequest{BasePlanIdx: current.Plan.Idx, Candidate: bad}, 400, "INVALID_ARGUMENT")
		call("POST", plans, admin, types.CreateLimitPlanRequest{RequestKey: "invalid_preview_key", Name: bad.Name, MinAmount: bad.MinAmount, MaxAmount: bad.MaxAmount, DailyOutgoingLimit: bad.DailyOutgoingLimit}, 400, "INVALID_ARGUMENT")
	}
	_, raw = call("POST", plans+"/preview", admin, types.PreviewLimitPlanRequest{BasePlanIdx: current.Plan.Idx, Candidate: draft}, 200, "OK")
	var result types.LimitPlanPreviewData
	if err := json.Unmarshal(raw, &result); err != nil || result.BasePlan != current.Plan || result.BaseUserCount != before[2] || result.Candidate.Name != "Narrow" || result.Candidate.MinAmount != "1.50" || result.Candidate.MaxAmount != "2.00" || counts() != before {
		t.Fatal("preview must only validate and compare", result, err)
	}
	draft = result.Candidate
	_, raw = call("POST", plans, admin, types.CreateLimitPlanRequest{RequestKey: "narrow_limit_preview", Name: draft.Name, MinAmount: draft.MinAmount, MaxAmount: draft.MaxAmount, DailyOutgoingLimit: draft.DailyOutgoingLimit}, 200, "OK")
	var plan types.TransferLimitPlan
	if err := json.Unmarshal(raw, &plan); err != nil || plan.Idx == current.Plan.Idx || read() != current {
		t.Fatal("creating a new plan reassigned a user", err)
	}
	err = s.Tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		amount := decimal.NewFromInt(5)
		_, e := s.Accounts.Post(ctx, tx, account.Posting{
			Source:  account.Source{Type: account.BusinessDeposit, ID: 884111, Action: account.ActionPost},
			Entries: []account.Entry{account.Credit(actor.UserID, model.KindUSD, amount), {System: account.SystemUSDClearing, Side: account.SideDebit, Amount: amount}},
		})
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	preview := func() types.UserLimitPlanPreviewData {
		t.Helper()
		_, raw := call("GET", path+"/preview?planIdx="+plan.Idx, admin, nil, 200, "OK")
		var v types.UserLimitPlanPreviewData
		if err := json.Unmarshal(raw, &v); err != nil || v.Proposed != plan || v.Current != read() {
			t.Fatal("assignment preview", v, err)
		}
		return v
	}
	before = counts()
	initial := preview()
	if initial.MaxAfter != "2.00" || initial.MaxBefore != current.Plan.MaxAmount || counts() != before {
		t.Fatal("unexpected initial impact", initial)
	}
	assignment := map[string]string{"expectedPlanIdx": current.Plan.Idx, "planIdx": plan.Idx, "reason": "change single account", "expectedUsedToday": current.UsedToday}
	call("PUT", path, admin, assignment, 400, "INVALID_ARGUMENT")
	assignment["expectedResetAt"] = "2000-01-01T00:00:00Z"
	call("PUT", path, admin, assignment, 409, "CONFLICT")
	assignment["expectedResetAt"] = current.ResetAt
	original := transfer.Request{Key: "before_limit_change", RecipientID: recipientID, Amount: decimal.NewFromInt(1)}
	first, err := s.Transfers.Submit(ctx, actor, original)
	if err != nil {
		t.Fatal(err)
	}
	call("PUT", path, admin, assignment, 409, "CONFLICT")
	partial := preview()
	if partial.Current.Plan != current.Plan || partial.Current.UsedToday != "1.00" || partial.RemainingAfter != "1.00" || partial.MaxAfter != "0.00" {
		t.Fatal("partial quota below minimum or stale assignment not rolled back", partial)
	}
	if _, err = s.Transfers.Submit(ctx, actor, transfer.Request{Key: "second_limit_change", RecipientID: recipientID, Amount: decimal.RequireFromString("1.01")}); err != nil {
		t.Fatal(err)
	}
	over := preview()
	if over.RemainingAfter != "0.00" || over.MaxAfter != "0.00" || over.Current.UsedToday != "2.01" {
		t.Fatal("exhausted plan", over)
	}
	assignment["expectedUsedToday"] = over.Current.UsedToday
	assignment["expectedResetAt"] = over.Current.ResetAt
	call("PUT", path, admin, assignment, 200, "OK")
	// A lost reply remains recoverable even when the reviewed day is now stale.
	assignment["expectedResetAt"] = time.Unix(0, 0).UTC().Format(time.RFC3339)
	call("PUT", path, admin, assignment, 200, "OK")
	after := read()
	if after.Plan != plan || after.UsedToday != over.Current.UsedToday || after.RemainingToday != "0.00" {
		t.Fatal("reset usage or wrong plan", after)
	}
	replayed, err := s.Transfers.Submit(ctx, actor, original)
	if err != nil || first.Id != replayed.Id || replayed.LimitPlanId.Int64 != customer.User.TransferLimitPlanId {
		t.Fatal("rewrote accepted transfer", replayed, err)
	}
}
