//go:build integration

package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
)

const merchantLookupPath = "/v1/admin/merchants/lookup"

func managedMerchant(t *testing.T, call orderHTTPCall, admin, by, value string) types.ManagedMerchantData {
	t.Helper()
	_, raw := call("POST", merchantLookupPath, admin, types.ManagedMerchantLookupRequest{By: by, Value: value}, 200, "OK")
	var v types.ManagedMerchantData
	if err := json.Unmarshal(raw, &v); err != nil || v.Profile.MerchantIdx == "" {
		t.Fatal("merchant lookup", err, v)
	}
	return v
}

func managedOrders(t *testing.T, call orderHTTPCall, admin, merchantIdx, query string) []types.MerchantOrderExportRow {
	t.Helper()
	_, raw := call("GET", "/v1/admin/merchants/"+merchantIdx+"/orders"+query, admin, nil, 200, "OK")
	var v types.ManagedMerchantOrdersData
	if err := json.Unmarshal(raw, &v); err != nil || v.Items == nil || strings.Contains(string(raw), "payUrl") || strings.Contains(string(raw), "telegramUrl") || strings.Contains(string(raw), "shareToken") {
		t.Fatal("invalid admin order summaries", err)
	}
	return v.Items
}

func checkPausedMerchant(t *testing.T, call orderHTTPCall, admin, merchant, idx, other string) {
	t.Helper()
	path := "/v1/admin/merchants/" + idx
	call("POST", merchantLookupPath, merchant, types.ManagedMerchantLookupRequest{By: bo.LookupMerchant, Value: idx}, 401, "UNAUTHENTICATED")
	call("POST", merchantLookupPath, admin, types.ManagedMerchantLookupRequest{By: bo.LookupEmail, Value: "bad"}, 400, "INVALID_ARGUMENT")
	call("GET", path+"/orders", merchant, nil, 401, "UNAUTHENTICATED")
	call("GET", path+"/settlements", merchant, nil, 401, "UNAUTHENTICATED")
	call("GET", path+"/settlements?settlementIdx=bad", admin, nil, 400, "INVALID_ARGUMENT")
	call("GET", path+"/orders?page=0", admin, nil, 400, "INVALID_ARGUMENT")
	a := managedOrders(t, call, admin, idx, "?orderNo=shop-001")
	b := managedOrders(t, call, admin, other, "?orderNo=shop-001")
	if len(a) != 1 || len(b) != 1 || a[0].Idx == b[0].Idx || a[0].OrderNo != b[0].OrderNo || a[0].Idx == "" {
		t.Fatal("same-number merchant orders", a, b)
	}
	if len(managedOrders(t, call, admin, idx, "?orderIdx="+b[0].Idx)) != 0 || len(managedOrders(t, call, admin, idx, "?orderNo=shop-001&page=2")) != 0 {
		t.Fatal("wrong scope or page")
	}
	_, raw := call("GET", path+"/settlements", admin, nil, 200, "OK")
	var rows types.SolSettlementListData
	if err := json.Unmarshal(raw, &rows); err != nil || rows.Items == nil || len(rows.Items) != 0 {
		t.Fatal("unexpected settlements", err, rows)
	}
}
