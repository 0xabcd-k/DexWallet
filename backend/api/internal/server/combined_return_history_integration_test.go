//go:build integration

package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
)

func checkReturnHistory(t *testing.T, call orderHTTPCall, payer, other, share, balance string, pending, returned int) {
	t.Helper()
	status := "processing"
	if pending == 0 {
		status = "completed"
	}
	var ref string
	for _, scope := range []string{"account", "chain"} {
		page := businessHistory(t, call, payer, scope+"&status="+status)
		matches := 0
		for _, item := range page.Items {
			if item.MerchantOrderToken == share && item.BusinessType == "combined_return" {
				matches++
				if item.Status != status || ref != "" && item.BusinessIdx != ref {
					t.Fatal("return history mismatch", item)
				}
				ref = item.BusinessIdx
			}
		}
		if matches != 1 || ref == "" {
			t.Fatal(scope, "expected one return per order", page)
		}
		filters := scope + "&businessIdx=" + ref
		found := false
		for _, item := range businessHistory(t, call, payer, filters).Items {
			if item.BusinessType == "combined_return" && item.MerchantOrderToken == share && item.Status == status {
				found = true
			}
		}
		if !found {
			t.Fatal("lost return when searching by original payment reference", ref)
		}
		if rows := businessHistory(t, call, other, filters); len(rows.Items) != 0 {
			t.Fatal("unrelated account found return", rows)
		}
	}
	for _, token := range []string{payer, other} {
		_, raw := call("POST", "/v1/user/merchant-checkout", token, map[string]string{"code": share}, 200, "OK")
		var row types.MerchantCheckoutData
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		if token == other {
			if len(row.CombinedReturns) > 0 {
				t.Fatal("checkout code exposed someone else's release")
			}
			continue
		}
		if len(row.CombinedReturns) != 1 {
			t.Fatal("wrong number of principal releases", row.CombinedReturns)
		}
		got := row.CombinedReturns[0]
		if _, err := time.Parse(time.RFC3339Nano, got.ReleasedAt); err != nil || got.ReleasedUsd != balance || got.PendingCount != pending || got.ReturnedCount != returned {
			t.Fatal("release or receipt count", got, err)
		}
	}
	_, raw := call("GET", "/v1/user/account-entries?activity=released", payer, nil, 200, "OK")
	var entries types.AccountEntriesData
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	linked := 0
	for _, v := range entries.Entries {
		if v.MerchantOrderToken == share {
			linked++
			if v.Activity != "released" || v.Amount != balance {
				t.Fatal("unexpected linked release", v)
			}
		}
	}
	if linked != 1 {
		t.Fatal("expected a single linked principal release", linked)
	}
}
