//go:build integration

package server

import (
	"context"
	"encoding/json"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
	"net/http"
	"testing"
	"time"
)

type wdChannel struct{}

func (wdChannel) QuoteSolWithdrawal(context.Context, int64, string, string, decimal.Decimal) (chainassets.WithdrawalTerms, error) {
	return chainassets.WithdrawalTerms{Rate: decimal.NewFromInt(100), NetAtoms: decimal.NewFromInt(49995000), FeeAtoms: decimal.NewFromInt(5000), RateVersion: "mock", RateSource: "test_sheet", ExpiresAt: time.Now().UTC().Add(time.Minute)}, nil
}
func checkWithdrawalHTTP(t *testing.T, s *shared.ServiceContext, admin, payer, merchant, idx string, origin *string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	cfg := &withdrawal.Config{Treasury: "test treasury", MinUSD: "5", MaxUSD: "25", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Review}}
	original := s.Withdrawals
	origCfg := s.Config.Withdrawal
	defer func() { s.Withdrawals = original; s.Config.Withdrawal = origCfg; *origin = "" }()
	s.Config.Withdrawal = cfg
	s.Withdrawals = withdrawal.New(sqlx.NewSqlConnFromDB(s.DB), s.Tx, s.Users, s.Accounts, wdChannel{}, cfg)
	codec, _ := idcodec.New(s.Config.IDSecret, idcodec.User)
	id, e := codec.Decode(idx)
	if e != nil {
		t.Fatal(e)
	}
	// Seed sufficient test USD without depending on prior tests' reward balances.
	e = s.Tx.TransactCtx(context.Background(), func(ctx context.Context, tx sqlx.Session) error {
		amount := decimal.NewFromInt(5)
		_, err := s.Accounts.Post(ctx, tx, account.Posting{
			Source:  account.Source{Type: account.BusinessDeposit, ID: 997500 + id, Action: account.ActionPost},
			Entries: []account.Entry{{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: amount}, account.Credit(id, accounts.KindUSD, amount)},
		})
		return err
	})
	if e != nil {
		t.Fatal(e)
	}
	const path = "/v1/user/withdrawals"
	req := map[string]string{"totalUsd": "5", "recipient": "9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf"}
	*origin = "https://mini.example.test"
	call("POST", path+"/quote", payer, req, 403, "PERMISSION_DENIED")
	*origin = "https://localhost"
	call("GET", "/v1/user/withdrawal-channel", payer, nil, 200, "OK")
	_, raw := call("POST", path+"/quote", payer, req, 200, "OK")
	var order types.WithdrawalData
	if e = json.Unmarshal(raw, &order); e != nil || order.Idx == "" || order.Status != withdrawal.Quoted || order.NetQuantity != "0.049995" || order.FeeUsd != "0.0005" {
		t.Fatal(order, e)
	}
	orderPath := path + "/" + order.Idx
	*origin = "https://mini.example.test"
	call("POST", orderPath+"/confirm", payer, nil, 403, "PERMISSION_DENIED")
	*origin = "https://localhost"
	for range 2 {
		_, raw = call("POST", orderPath+"/confirm", payer, nil, 200, "OK")
		if e = json.Unmarshal(raw, &order); e != nil || order.Status != withdrawal.PendingReview {
			t.Fatal(order, e)
		}
	}
	*origin = "https://mini.example.test"
	call("GET", orderPath, payer, nil, 200, "OK")
	call("GET", path, payer, nil, 200, "OK")
	const queue = "/v1/admin/withdrawals"
	call("GET", queue, merchant, nil, 401, "UNAUTHENTICATED")
	_, raw = call("GET", queue, admin, nil, 200, "OK")
	var items types.WithdrawalQueueData
	if e = json.Unmarshal(raw, &items); e != nil || len(items.Items) != 1 || items.Items[0].UserIdx != idx {
		t.Fatal(items, e)
	}
	for range 2 {
		_, raw = call("POST", queue+"/"+order.Idx+"/review", admin, map[string]string{"decision": "reject", "reason": "checked"}, 200, "OK")
		if e = json.Unmarshal(raw, &order); e != nil || order.Status != withdrawal.Rejected {
			t.Fatal(order, e)
		}
	}
	var count int
	if e = s.DB.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action='review_withdrawal'").Scan(&count); e != nil || count != 1 {
		t.Fatal("admin audit", count, e)
	}
}
