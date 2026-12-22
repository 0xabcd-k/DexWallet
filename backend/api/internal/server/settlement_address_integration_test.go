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

func checkSettlementAddresses(t *testing.T, s *shared.ServiceContext, admin, merchant, other, idx, otherIdx string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	const own = "/v1/merchant/settlement-addresses"
	const queue = "/v1/admin/settlement-addresses"
	read := func(token string) types.MerchantSettlementAddressesData {
		t.Helper()
		_, raw := call("GET", own, token, nil, 200, "OK")
		var d types.MerchantSettlementAddressesData
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	readVersion := func(version int64) types.SettlementAddressVersion {
		t.Helper()
		_, raw := call("GET", own+"/"+strconv.FormatInt(version, 10), merchant, nil, 200, "OK")
		var v types.SettlementAddressVersion
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	pending := func() []types.SettlementAddressVersion {
		t.Helper()
		_, raw := call("GET", queue, admin, nil, 200, "OK")
		var list types.PendingSettlementAddressesData
		if err := json.Unmarshal(raw, &list); err != nil {
			t.Fatal(err)
		}
		return list.Items
	}
	review := func(version int64, op, reason string, status int, code string) {
		t.Helper()
		call("POST", queue+"/"+idx+"/"+strconv.FormatInt(version, 10)+"/review", admin, types.ReviewSettlementAddressRequest{Decision: op, Reason: reason}, status, code)
	}
	empty := read(merchant)
	if !empty.CanSubmit || empty.CurrentVersion != 0 || len(empty.Versions) != 0 || len(empty.Assets) == 0 {
		t.Fatal("first setup", empty)
	}
	for _, opt := range empty.Assets {
		if strings.Contains(opt.Network, "mainnet") {
			t.Fatal("mainnet available", opt)
		}
	}
	input := types.SubmitSettlementAddressRequest{MerchantIdx: idx, Network: chainassets.BaseSepolia, AssetId: chainassets.BaseSepoliaETH, Address: "0x1111111111111111111111111111111111111111"}
	for _, change := range []func(*types.SubmitSettlementAddressRequest){
		func(x *types.SubmitSettlementAddressRequest) {
			x.Network = "base-mainnet"
			x.AssetId = "base-mainnet:eth"
		},
		func(x *types.SubmitSettlementAddressRequest) { x.AssetId = "solana-devnet:usdc" },
		func(x *types.SubmitSettlementAddressRequest) { x.Address = "invalid" },
	} {
		bad := input
		change(&bad)
		call("POST", own, merchant, bad, 400, "INVALID_ARGUMENT")
	}
	call("POST", own, other, input, 404, "NOT_FOUND")
	foreign := input
	foreign.MerchantIdx = otherIdx
	call("POST", own, other, foreign, 409, "CONFLICT")
	call("GET", queue, merchant, nil, 401, "UNAUTHENTICATED")
	ctx := context.Background()
	m, err := s.Backoffice.Authenticate(ctx, bo.Merchant, merchant, "address submit")
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := s.Backoffice.SubmitSettlementAddress(ctx, m.Actor, s.ChainAssets, idx, 0, chainassets.TargetInput{Network: input.Network, AssetID: input.AssetId, Address: input.Address})
			results <- err
		}()
	}
	oneSuccess := func() {
		t.Helper()
		pass, conflict := 0, 0
		for range 2 {
			err := <-results
			var app *apperror.Error
			switch {
			case err == nil:
				pass++
			case errors.As(err, &app) && app.Code == apperror.Conflict:
				conflict++
			default:
				t.Fatal(err)
			}
		}
		if pass != 1 || conflict != 1 {
			t.Fatal("concurrent requests", pass, conflict)
		}
	}
	oneSuccess()
	if got := read(merchant); got.CanSubmit || got.CurrentVersion != 0 || got.LatestVersion != 1 || len(got.Versions) != 1 {
		t.Fatal("unapproved first address", got)
	}
	if work := readWorkbench(t, call, admin, "?scope=review&sort=newest"); len(work.Items) == 0 || work.Items[0].Kind != "address" || work.Items[0].MerchantIdx != idx || work.Items[0].Version != 1 || work.Items[0].SinceAt <= 0 {
		t.Fatal("address work", work)
	}
	if q := pending(); len(q) != 1 || q[0] != readVersion(1) || q[0].Address != input.Address || q[0].AssetId != input.AssetId || q[0].MerchantIdx != idx {
		t.Fatal("incomplete review target", q)
	}
	competing := input
	competing.ExpectedVersion = 1
	call("POST", own, merchant, competing, 409, "CONFLICT")
	call("GET", own+"/1?merchantIdx="+idx, other, nil, 404, "NOT_FOUND")
	review(1, bo.Approve, " ", 400, "INVALID_ARGUMENT")
	review(1, bo.Approve, "first verified", 200, "OK")
	a := readVersion(1)
	if a.State != bo.AddressApproved || read(merchant).CurrentVersion != 1 {
		t.Fatal("first approval", a)
	}
	input.Address = "0x2222222222222222222222222222222222222222"
	input.AssetId = "base-sepolia:usdc"
	call("POST", own, merchant, input, 409, "CONFLICT")
	input.ExpectedVersion = 1
	call("POST", own, merchant, input, 200, "OK")
	if v := readIntegration(t, call, merchant); v.CurrentVersion != 1 || v.LatestVersion != 2 || len(v.Addresses) != 2 || v.Addresses[0].State != bo.Pending || v.Addresses[1] != a {
		t.Fatal("pending version obscured approved address", v)
	}
	if d := read(merchant); d.CurrentVersion != 1 || d.LatestVersion != 2 || len(d.Versions) != 2 || d.CanSubmit {
		t.Fatal("change replaced active destination", d)
	}
	review(2, bo.Return, "verify recipient", 200, "OK")
	if d := read(merchant); !d.CanSubmit || d.CurrentVersion != 1 || readVersion(2).Reason != "verify recipient" {
		t.Fatal("return changed current", d)
	}
	input.ExpectedVersion = 2
	call("POST", own, merchant, input, 200, "OK")
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit ADD CONSTRAINT test_address_audit CHECK (reason<>'rollback address' OR result<>'success')"); err != nil {
		t.Fatal(err)
	}
	review(3, bo.Approve, "rollback address", 500, "INTERNAL_ERROR")
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit DROP CHECK test_address_audit"); err != nil {
		t.Fatal(err)
	}
	if read(merchant).CurrentVersion != 1 || readVersion(3).State != bo.Pending {
		t.Fatal("failed audit changed current address")
	}
	actor, err := s.Backoffice.Authenticate(ctx, bo.Admin, admin, "address review")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		go func() {
			_, err := s.Backoffice.ReviewSettlementAddress(ctx, actor.Actor, s.ChainAssets, idx, 3, bo.Approve, "verified revised address")
			results <- err
		}()
	}
	oneSuccess()
	d := read(merchant)
	if d.CurrentVersion != 3 || d.LatestVersion != 3 || len(d.Versions) != 1 || d.Versions[0].Address != input.Address || readVersion(1) != a || len(pending()) != 0 {
		t.Fatal("new current or old snapshot", d)
	}

	_, raw := call("GET", "/v1/merchant/funds", merchant, nil, 200, "OK")
	var funds types.MerchantFundsData
	if err := json.Unmarshal(raw, &funds); err != nil || funds.MerchantIdx != idx || funds.AddressVersion != 3 || funds.Address != input.Address ||
		funds.CanApply || funds.CanQuote || funds.AvailableUsd != "0.00" || funds.MinimumUsd != "10.00" {
		t.Fatal("funds with unsupported settlement destination", funds, err)
	}
	// Chain preflights must enforce the route's audience before looking up
	// a settlement or testing whether the destination is enabled.
	quote := types.QuoteSolSettlementRequest{AddressVersion: 3, AmountUsd: "10"}
	call("POST", "/v1/merchant/sol-settlements/quote", admin, quote, 401, "UNAUTHENTICATED")
	call("POST", "/v1/merchant/sol-settlements/quote", merchant, quote, 403, "PERMISSION_DENIED")
	missing, err := s.Backoffice.Idx(bo.SolSettlementRealm, 1)
	if err != nil {
		t.Fatal(err)
	}
	requote := "/v1/merchant/sol-settlements/" + missing + "/requote"
	call("POST", requote, admin, types.RequoteSolSettlementRequest{}, 401, "UNAUTHENTICATED")
	call("POST", requote, merchant, types.RequoteSolSettlementRequest{}, 404, "NOT_FOUND")
	for action, body := range map[string]any{
		"approve":        types.ApproveSolSettlementRequest{QuoteIdx: "missing", Reason: "verify settlement"},
		"request-payout": types.RequestSolPayoutRequest{QuoteIdx: "missing"},
	} {
		path := "/v1/admin/sol-settlements/" + missing + "/" + action
		call("POST", path, merchant, body, 401, "UNAUTHENTICATED")
		call("POST", path, admin, body, 404, "NOT_FOUND")
	}
	for path, token := range map[string]string{"/v1/merchant/sol-settlements": merchant, "/v1/admin/sol-settlements": admin} {
		_, raw = call("GET", path, token, nil, 200, "OK")
		var list types.SolSettlementListData
		if err := json.Unmarshal(raw, &list); err != nil || list.Items == nil || len(list.Items) != 0 {
			t.Fatal("empty settlements", list, err)
		}
	}
}
