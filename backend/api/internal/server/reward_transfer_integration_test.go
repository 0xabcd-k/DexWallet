//go:build integration

package server

import (
	"context"
	"encoding/json"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	rt "github.com/0xabcd-k/DexWallet/backend/logic/rewardtransfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
	"net/http"
	"testing"
)

func checkRewardTransferHTTP(t *testing.T, s *shared.ServiceContext, adminToken, productToken, merchantToken, productIdx string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	ctx := context.Background()
	codec, _ := idcodec.New(s.Config.IDSecret, idcodec.User)
	id, err := codec.Decode(productIdx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec("INSERT INTO user_reward_state(user_id,pro_progress,pro_unlocked_at) VALUES(?,2000,UTC_TIMESTAMP(6))", id); err != nil {
		t.Fatal(err)
	}
	err = s.Tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		_, err := s.Accounts.Post(ctx, tx, account.Posting{Source: account.Source{Type: account.BusinessReward, ID: 999710 + id, Action: account.ActionPost}, Entries: []account.Entry{account.Credit(id, accounts.KindRewardUSD, decimal.NewFromInt(10)), {System: account.SystemRewardExpense, Side: account.SideDebit, Amount: decimal.NewFromInt(10)}}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Review}
	s.RewardTransfers = rt.New(sqlx.NewSqlConnFromDB(s.DB), s.Tx, s.Accounts, cfg.Assessor())
	call("GET", "/v1/user/reward-transfer-state", "", nil, 401, "UNAUTHENTICATED")
	call("GET", "/v1/admin/reward-transfers", productToken, nil, 401, "UNAUTHENTICATED")
	call("GET", "/v1/admin/reward-transfers", merchantToken, nil, 401, "UNAUTHENTICATED")
	_, raw := call("GET", "/v1/user/reward-transfer-state", productToken, nil, 200, "OK")
	var state types.RewardTransferStateData
	if err = json.Unmarshal(raw, &state); err != nil || !state.Pro || state.RewardUsd != "10.00" {
		t.Fatal(state, err)
	}
	{
		key := "http_reward_approve1"
		decision := rt.Approve
		req := types.RewardTransferRequest{RequestKey: key, Amount: "2.00"}
		_, raw = call("POST", "/v1/user/reward-transfers", productToken, req, 200, "OK")
		var result types.RewardTransferData
		if err = json.Unmarshal(raw, &result); err != nil || result.Status != rt.PendingReview || result.UserIdx != productIdx {
			t.Fatal(result, err)
		}
		for _, token := range []string{"", productToken, merchantToken} {
			call("GET", reviewsPath, token, nil, 401, "UNAUTHENTICATED")
		}
		for _, q := range []string{"?page=0", "?scope=payment", "?view=successful"} {
			call("GET", reviewsPath+q, adminToken, nil, 400, "INVALID_ARGUMENT")
		}
		if list := readReviews(t, call, adminToken, ""); len(list) != 1 || list[0].Kind != "reward" || list[0].Idx != result.Idx ||
			list[0].UserIdx != productIdx || list[0].AmountUsd != "2.00" || list[0].HeldUsd != "2.00" || list[0].SubmittedAt <= 0 || list[0].ReviewedAt != 0 {
			t.Fatal("pending reward", list)
		}
		if list := readReviews(t, call, adminToken, "?scope=reward&page=2"); len(list) != 0 {
			t.Fatal("empty page", list)
		}
		changeRestriction(t, call, adminToken, productIdx, "reward_transfer", "restrict")
		other := req
		other.RequestKey = "http_reward_blocked1"
		call("POST", "/v1/user/reward-transfers", productToken, other, 423, "TRANSACTION_RESTRICTED")
		call("POST", "/v1/user/reward-transfers", productToken, req, 200, "OK")
		call("GET", "/v1/user/reward-transfers/by-request/"+key, productToken, nil, 200, "OK")
		call("GET", "/v1/user/reward-transfers/"+result.Idx, productToken, nil, 200, "OK")
		call("GET", "/v1/admin/reward-transfers/"+result.Idx, adminToken, nil, 200, "OK")
		path := "/v1/admin/reward-transfers/" + result.Idx + "/review"
		call("POST", path, productToken, map[string]string{"decision": decision, "reason": "checked"}, 401, "UNAUTHENTICATED")
		call("POST", path, adminToken, map[string]string{"decision": decision, "reason": ""}, 400, "INVALID_ARGUMENT")
		// Audit failure must roll back resolution and wallet credit/refund.
		if _, err = s.DB.Exec("ALTER TABLE backoffice_audit ADD CONSTRAINT test_review_audit_fault CHECK (action <> 'review_reward_transfer')"); err != nil {
			t.Fatal(err)
		}
		call("POST", path, adminToken, map[string]string{"decision": decision, "reason": "checked"}, 500, "INTERNAL_ERROR")
		if list := readReviews(t, call, adminToken, "?scope=reward&view=history"); len(list) != 0 {
			t.Fatal("failed review appeared", list)
		}
		if _, err = s.DB.Exec("ALTER TABLE backoffice_audit DROP CHECK test_review_audit_fault"); err != nil {
			t.Fatal(err)
		}
		_, raw = call("POST", path, adminToken, map[string]string{"decision": decision, "reason": "checked"}, 200, "OK")
		changeRestriction(t, call, adminToken, productIdx, "reward_transfer", "restore")
		var reviewed types.RewardTransferAdminData
		if err = json.Unmarshal(raw, &reviewed); err != nil || reviewed.Transfer.Status == rt.PendingReview || reviewed.ReviewerIdx == "" {
			t.Fatal(reviewed, err)
		}
		call("POST", path, adminToken, map[string]string{"decision": decision, "reason": "checked"}, 200, "OK")
		if list := readReviews(t, call, adminToken, "?scope=reward"); len(list) != 0 {
			t.Fatal("resolved reward still pending", list)
		}
		if list := readReviews(t, call, adminToken, "?scope=reward&view=history"); len(list) != 1 || list[0].Idx != result.Idx || list[0].ReviewerIdx != reviewed.ReviewerIdx ||
			list[0].ReviewedAt < list[0].SubmittedAt || list[0].ReviewReason != "checked" || list[0].HeldUsd != "" || list[0].Before != rt.PendingReview || list[0].After != reviewed.Transfer.Status {
			t.Fatal("reward review replay", list)
		}
		opposite := rt.Approve
		if decision == rt.Approve {
			opposite = rt.Reject
		}
		call("POST", path, adminToken, map[string]string{"decision": opposite, "reason": "checked"}, 409, "CONFLICT")
	}
	// Rejection through HTTP, with original outcome safely recoverable.
	_, raw = call("POST", "/v1/user/reward-transfers", productToken, types.RewardTransferRequest{RequestKey: "http_reward_reject02", Amount: "2.00"}, 200, "OK")
	var rejected types.RewardTransferData
	if err = json.Unmarshal(raw, &rejected); err != nil {
		t.Fatal(err)
	}
	call("POST", "/v1/admin/reward-transfers/"+rejected.Idx+"/review", adminToken, map[string]string{"decision": "reject", "reason": "risk review rejected"}, 200, "OK")
	call("GET", "/v1/admin/reward-transfers?status=all&limit=1", adminToken, nil, 200, "OK")
	call("GET", "/v1/user/reward-transfers?limit=1", productToken, nil, 200, "OK")
	var count int
	if err = s.DB.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action='review_reward_transfer'").Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	var value string
	if err = s.DB.QueryRow("SELECT balance FROM user_account WHERE user_id=? AND kind='reward_usd'", id).Scan(&value); err != nil || !decimal.RequireFromString(value).Equal(decimal.NewFromInt(8)) {
		t.Fatal(value, err)
	}
}
