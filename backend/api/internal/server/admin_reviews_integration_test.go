//go:build integration

package server

import (
	"encoding/json"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
)

const reviewsPath = "/v1/admin/reviews"

func readReviews(t *testing.T, call orderHTTPCall, admin, query string) []types.AdminReviewItem {
	t.Helper()
	_, raw := call("GET", reviewsPath+query, admin, nil, 200, "OK")
	var data types.AdminReviewsData
	if err := json.Unmarshal(raw, &data); err != nil || data.Items == nil || data.HasMore {
		t.Fatal("unexpected review page", data, err)
	}
	return data.Items
}
