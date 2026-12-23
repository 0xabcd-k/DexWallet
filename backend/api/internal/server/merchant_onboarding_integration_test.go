//go:build integration

package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
)

const workbenchPath = "/v1/admin/workbench"

func readWorkbench(t *testing.T, call orderHTTPCall, admin, query string) types.AdminWorkbenchData {
	t.Helper()
	_, raw := call("GET", workbenchPath+query, admin, nil, 200, "OK")
	var d types.AdminWorkbenchData
	if err := json.Unmarshal(raw, &d); err != nil || d.AsOf <= 0 || d.Items == nil {
		t.Fatal("invalid workbench", err, d)
	}
	return d
}

func checkMerchantOnboarding(t *testing.T, s *shared.ServiceContext, admin, merchant string, account types.BackofficeAccount, call func(string, string, string, any, int, string) (http.Header, json.RawMessage), api http.Handler) {
	t.Helper()
	const own = "/v1/merchant/onboarding"
	const bind = "/v1/admin/enterprise-bindings"
	const list = "/v1/admin/merchant-applications"
	read := func(method, path, token string, body any) types.MerchantOnboardingData {
		t.Helper()
		_, raw := call(method, path, token, body, 200, "OK")
		var row types.MerchantOnboardingData
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		return row
	}
	call("GET", integrationPath, admin, nil, 401, "UNAUTHENTICATED")
	if v := readIntegration(t, call, merchant); v.State != bo.Unbound || v.Credential.CanManage || v.Credential.MerchantIdx != "" || v.Webhook.Available || v.Webhook.PublicKey != "" || len(v.Addresses) > 0 || v.BalancePaymentsEnabled {
		t.Fatal("integration before onboarding", v)
	}
	call("GET", "/v1/merchant/fund-statement", merchant, nil, 403, "PERMISSION_DENIED")
	call("GET", "/v1/merchant/dashboard", admin, nil, 401, "UNAUTHENTICATED")
	if v := readDashboard(t, call, merchant); v.State != bo.Unbound || v.MerchantIdx != "" || v.OrderCount != 0 {
		t.Fatal("unbound dashboard", v)
	}
	if r := read("GET", own, merchant, nil); r.State != bo.Unbound || r.EnterpriseIdx != "" {
		t.Fatal("existing unbound account", r)
	}
	call("GET", list, merchant, nil, 401, "UNAUTHENTICATED")
	bindInput := types.BindEnterpriseRequest{AccountIdx: account.Idx, Reason: "onboarding test"}
	r := read("POST", bind, admin, bindInput)
	if again := read("POST", bind, admin, bindInput); again != r || r.State != bo.Ready || r.EnterpriseIdx == account.Idx {
		t.Fatal("binding replay", r, again)
	}
	_, accounts := call("GET", "/v1/admin/accounts?realm=merchant", admin, nil, 200, "OK")
	if !strings.Contains(string(accounts), r.EnterpriseIdx) {
		t.Fatal("admin cannot see binding")
	}
	details := types.MerchantDetails{LegalName: "Example Enterprise"}
	input := types.SaveMerchantApplicationRequest{EnterpriseIdx: r.EnterpriseIdx, Operation: bo.SaveDraft, Details: details}
	draft := read("POST", own, merchant, input)
	if draft.State != bo.Draft || draft.Revision != 1 || draft.MerchantIdx == draft.EnterpriseIdx {
		t.Fatal("draft", draft)
	}
	call("POST", own, merchant, input, 409, "CONFLICT")
	input.Operation = bo.SubmitApplication
	call("POST", merchantLookupPath, admin, types.ManagedMerchantLookupRequest{By: bo.LookupMerchant, Value: draft.MerchantIdx}, 404, "NOT_FOUND")
	call("GET", "/v1/admin/merchants/"+draft.MerchantIdx+"/orders", admin, nil, 404, "NOT_FOUND")
	input.Revision = draft.Revision
	call("POST", own, merchant, input, 400, "INVALID_ARGUMENT")
	details.Region = "CN"
	details.RegistrationNumber = "Reg-01"
	details.ContactName = "Alice"
	details.ContactEmail = "alice@example.com"
	details.DisplayName = "Example Shop"
	details.Purpose = "Books"
	input.Details = details
	const reconcilePath = "/v1/admin/reconciliation"
	call("GET", reconcilePath, merchant, nil, 401, "UNAUTHENTICATED")
	call("GET", reconcilePath+"/evidence?kind=user_available&idx=1", merchant, nil, 401, "UNAUTHENTICATED")
	call("GET", reconcilePath+"?scope=outside", admin, nil, 400, "INVALID_ARGUMENT")
	call("GET", reconcilePath+"/evidence?kind=payment&idx=1", admin, nil, 400, "INVALID_ARGUMENT")
	_, result := call("GET", reconcilePath, admin, nil, 200, "OK")
	var report types.AdminReconciliationData
	if err := json.Unmarshal(result, &report); err != nil || report.AsOf <= 0 || report.Items == nil || len(report.Items) != 0 || report.PayableUsd != "0.00" || report.HeldUsd != "0.00" {
		t.Fatal("unexpected empty reconciliation", err, report)
	}
	const healthPath = "/v1/admin/channel-health"
	call("GET", healthPath, merchant, nil, 401, "UNAUTHENTICATED")
	_, snapshot := call("GET", healthPath, admin, nil, 200, "OK")
	var health types.AdminChannelHealthData
	if err := json.Unmarshal(snapshot, &health); err != nil || health.AsOf <= 0 || health.RateSource != "none" || len(health.Channels) != 4 {
		t.Fatal("unexpected channel health", err, health)
	}
	expected := map[string]bool{chainassets.BaseSepolia: true, chainassets.SolanaDevnet: true, chainassets.TRONNile: true, chainassets.TONTestnet: true}
	for _, ch := range health.Channels {
		if !expected[ch.NetworkId] || ch.EndpointConfigured || ch.Polls == nil || len(ch.Polls) != 0 || ch.Rates == nil || len(ch.Rates) != 0 || ch.DueCount != 0 {
			t.Fatal("wrong network or inactive channel reported activity", ch)
		}
		delete(expected, ch.NetworkId)
	}
	call("GET", workbenchPath, merchant, nil, 401, "UNAUTHENTICATED")
	call("GET", workbenchPath+"?scope=other", admin, nil, 400, "INVALID_ARGUMENT")
	call("GET", workbenchPath+"?page=0", admin, nil, 400, "INVALID_ARGUMENT")
	initial := readWorkbench(t, call, admin, "")
	pending := read("POST", own, merchant, input)
	dashboard := readWorkbench(t, call, admin, "?scope=review&sort=newest")
	if dashboard.Review != initial.Review+1 || len(dashboard.Items) == 0 || dashboard.Items[0].Kind != "application" || dashboard.Items[0].Idx != pending.MerchantIdx || dashboard.Items[0].Version != pending.Revision || dashboard.Items[0].SinceAt == 0 {
		t.Fatal("application missing", dashboard)
	}
	target := list + "?page=1&focusIdx=" + pending.MerchantIdx + "&version=" + strconv.FormatInt(pending.Revision, 10)
	_, rawFocus := call("GET", target, admin, nil, 200, "OK")
	var focused types.MerchantApplicationsData
	if json.Unmarshal(rawFocus, &focused) != nil || len(focused.Items) != 1 || focused.Items[0].MerchantIdx != pending.MerchantIdx {
		t.Fatal("focused application", focused)
	}
	call("GET", list+"?focusIdx="+pending.MerchantIdx, admin, nil, 400, "INVALID_ARGUMENT")
	reviewPath := list + "/" + pending.MerchantIdx + "/review"
	review := types.ReviewMerchantApplicationRequest{Decision: bo.Return, Revision: pending.Revision, Reason: "Describe the product range"}
	returned := read("POST", reviewPath, admin, review)
	if returned.State != bo.Returned || returned.Reason != review.Reason {
		t.Fatal("return", returned)
	}
	call("POST", reviewPath, admin, review, 409, "CONFLICT")
	input.Revision = returned.Revision
	input.Operation = bo.SaveDraft
	input.Details.Purpose = "Books and magazines"
	correcting := read("POST", own, merchant, input)
	if correcting.Reason != review.Reason || correcting.State != bo.Draft {
		t.Fatal("lost correction instructions", correcting)
	}
	input.Operation = bo.SubmitApplication
	input.Revision = correcting.Revision
	resubmitted := read("POST", own, merchant, input)
	_, rawFocus = call("GET", target, admin, nil, 200, "OK")
	if json.Unmarshal(rawFocus, &focused) != nil || len(focused.Items) != 0 {
		t.Fatal("old shortcut opened a newer application", focused)
	}
	if resubmitted.MerchantIdx != draft.MerchantIdx || resubmitted.Revision != correcting.Revision+1 || resubmitted.Reason != "" {
		t.Fatal("did not preserve identity", resubmitted)
	}
	_, raw := call("GET", list, admin, nil, 200, "OK")
	var queue types.MerchantApplicationsData
	if json.Unmarshal(raw, &queue) != nil || len(queue.Items) != 1 || queue.Items[0] != resubmitted {
		t.Fatal("review queue", queue)
	}
	ctx := context.Background()
	auth, err := s.Backoffice.Authenticate(ctx, bo.Admin, admin, "onboarding-review")
	if err != nil {
		t.Fatal(err)
	}
	// Inject a failure at the last write. Approval and the registration claim must roll back together.
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit ADD CONSTRAINT test_review_audit CHECK (reason<>'blocked approval' OR result<>'success')"); err != nil {
		t.Fatal(err)
	}
	call("POST", reviewPath, admin, types.ReviewMerchantApplicationRequest{Decision: bo.Approve, Revision: resubmitted.Revision, Reason: "blocked approval"}, 500, "INTERNAL_ERROR")
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit DROP CHECK test_review_audit"); err != nil {
		t.Fatal(err)
	}
	var claimed int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM merchant_enterprise WHERE registration_number IS NOT NULL").Scan(&claimed); err != nil || claimed != 0 {
		t.Fatal("partial registration claim", claimed, err)
	}
	if after := read("GET", own, merchant, nil); after != resubmitted {
		t.Fatal("partial approval", after)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := s.Backoffice.ReviewApplication(ctx, auth.Actor, draft.MerchantIdx, resubmitted.Revision, bo.Approve, "verified")
			results <- err
		}()
	}
	var approved, stale int
	for range 2 {
		err := <-results
		var business *apperror.Error
		if err == nil {
			approved++
		} else if errors.As(err, &business) && business.Code == apperror.Conflict {
			stale++
		} else {
			t.Fatal(err)
		}
	}
	active := read("GET", own, merchant, nil)
	if approved != 1 || stale != 1 || active.State != bo.Active {
		t.Fatal("concurrent approval", approved, stale, active)
	}
	for _, key := range []types.ManagedMerchantLookupRequest{
		{By: bo.LookupMerchant, Value: active.MerchantIdx}, {By: bo.LookupEnterprise, Value: active.EnterpriseIdx},
		{By: bo.LookupAccount, Value: account.Idx}, {By: bo.LookupEmail, Value: " " + active.AccountEmail + " "},
	} {
		v := managedMerchant(t, call, admin, key.By, key.Value)
		if v.Profile != active || v.AccountIdx != account.Idx || v.AccountStatus != "active" || v.AvailableUsd != "0.00" {
			t.Fatal("merchant profile or starting balance mismatch", v)
		}
	}
	paused := read("POST", reviewPath, admin, types.ReviewMerchantApplicationRequest{Decision: bo.Pause, Revision: active.Revision, Reason: "pause new orders"})
	_, pausedAddressRaw := call("GET", "/v1/merchant/settlement-addresses", merchant, nil, 200, "OK")
	var pausedAddresses types.MerchantSettlementAddressesData
	if err := json.Unmarshal(pausedAddressRaw, &pausedAddresses); err != nil || !pausedAddresses.CanSubmit {
		t.Fatal("pause for new payments blocked settlement address maintenance", pausedAddresses, err)
	}
	resumed := read("POST", reviewPath, admin, types.ReviewMerchantApplicationRequest{Decision: bo.Resume, Revision: paused.Revision, Reason: "restored"})
	if paused.State != bo.Paused || resumed.State != bo.Active || resumed.Details != input.Details {
		t.Fatal("pause/resume", resumed)
	}
	var first string
	if err := s.DB.QueryRow("SELECT JSON_UNQUOTE(JSON_EXTRACT(details_json,'$.Purpose')) FROM merchant_application WHERE revision=?", pending.Revision).Scan(&first); err != nil || first != "Books" {
		t.Fatal("lost submitted version", first, err)
	}

	other, err := s.Backoffice.Create(ctx, auth.Actor, bo.Merchant, "other-shop@example.com", "other-temporary-pass", "isolation test")
	if err != nil {
		t.Fatal(err)
	}
	other, err = s.Backoffice.ChangePassword(ctx, bo.Actor{Realm: bo.Merchant, ID: other.Id, Version: other.AuthVersion}, "other-temporary-pass", "other-changed-pass")
	if err != nil {
		t.Fatal(err)
	}
	otherToken, _, err := s.Backoffice.Issue(bo.Merchant, other)
	if err != nil {
		t.Fatal(err)
	}
	otherIdx, err := s.Backoffice.Idx(bo.Merchant, other.Id)
	if err != nil {
		t.Fatal(err)
	}
	foreign := read("POST", bind, admin, types.BindEnterpriseRequest{AccountIdx: otherIdx, Reason: "second enterprise"})
	call("POST", own, otherToken, input, 404, "NOT_FOUND")
	ownOther := read("GET", own+"?merchantIdx="+active.MerchantIdx, otherToken, nil)
	if ownOther.State != bo.Ready || ownOther.EnterpriseIdx != foreign.EnterpriseIdx || ownOther.Details.LegalName != "" {
		t.Fatal("foreign read", ownOther)
	}
	input.EnterpriseIdx = foreign.EnterpriseIdx
	input.Revision = 0
	otherAuth, err := s.Backoffice.Authenticate(ctx, bo.Merchant, otherToken, "parallel merchant submission")
	if err != nil {
		t.Fatal(err)
	}
	saved := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := s.Backoffice.SaveApplication(ctx, otherAuth.Actor, foreign.EnterpriseIdx, 0, bo.SubmitApplication, bo.MerchantDetails(input.Details))
			saved <- err
		}()
	}
	var created, conflicts int
	for range 2 {
		var business *apperror.Error
		err := <-saved
		if err == nil {
			created++
		} else if errors.As(err, &business) && business.Code == apperror.Conflict {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	duplicate := read("GET", own, otherToken, nil)
	if duplicate.Revision != 1 || created != 1 || conflicts != 1 {
		t.Fatal("concurrent initial submission", duplicate, created, conflicts)
	}

	call("POST", list+"/"+duplicate.MerchantIdx+"/review", admin, types.ReviewMerchantApplicationRequest{Revision: duplicate.Revision, Decision: bo.Approve, Reason: "duplicate registration"}, 409, "MERCHANT_REGISTRATION_IN_USE")
	if still := read("GET", own, otherToken, nil); still.State != bo.Pending || still.Revision != duplicate.Revision {
		t.Fatal("duplicate approval changed state", still)
	}
	checkSettlementAddresses(t, s, admin, merchant, otherToken, resumed.MerchantIdx, duplicate.MerchantIdx, call)
	checkMerchantAPI(t, s, admin, merchant, otherToken, resumed, duplicate, call, api)
}
