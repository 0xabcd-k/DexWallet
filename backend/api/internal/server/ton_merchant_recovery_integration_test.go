//go:build integration

package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type merchantPayerHistory struct {
	deposit.TonDepositNetwork
	audit chainassets.TONAuthorizationAudit
}

func (n *merchantPayerHistory) AuditTONDepositAuthorization(context.Context, chainassets.DepositPreview, string, string) (chainassets.TONAuthorizationAudit, error) {
	return n.audit, nil
}

// Restore an expired, accepted test signature. An unbroadcast platform request
// does not by itself prove that the payer's internal W5 message was never used.
func checkUnsentMerchantTON(t *testing.T, s *shared.ServiceContext, payerID, sourceID int64, ticket string, call orderHTTPCall) {
	t.Helper()
	data, err := os.ReadFile("../../../logic/chainreceipt/testdata/ton-merchant-payment.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Original                      chainassets.DepositPreview
		UserSignature, OrderSignature string
	}
	if err = json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	q := f.Original
	r, err := q.BindTONDeposit(f.UserSignature, f.OrderSignature)
	if err != nil {
		t.Fatal(err)
	}
	execSQL := func(query string, args ...any) int64 {
		t.Helper()
		r, e := s.DB.Exec(query, args...)
		if e != nil {
			t.Fatal(e)
		}
		v, e := r.LastInsertId()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	const share = "ad6c1d607f58472a9035436fc48fea48"
	order := execSQL(`INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) SELECT merchant_id,'ton-history',merchant_name,title,amount_usd,15,methods,?,pay_url,'open',UTC_TIMESTAMP()+INTERVAL 15 MINUTE FROM merchant_order WHERE id=?`, share, sourceID)
	// Reserve through the normal endpoint, then restore the original acceptance timestamps.
	temp := time.Now().Add(time.Minute)
	offer := chainassets.MerchantTONPreview{OrderIdx: q.MerchantOrderIdx, AmountUSD: q.TargetUSD, FailureBudgetUSD: q.TONFailureFeeCapUSD, ChangeBudgetUSD: q.TONChangeCapUSD, ExpiresAt: temp.UnixMilli()}
	snapshot, _ := json.Marshal(offer)
	execSQL("INSERT INTO merchant_ton_fee_quote(quote_idx,order_id,payer_id,snapshot_json,expires_at) VALUES(?,?,?,?,?)", q.QuoteIdx, order, payerID, string(snapshot), temp)
	call("POST", "/v1/user/merchant-checkout/reserve-ton-fees", ticket, types.MerchantTonReserveRequest{ShareToken: share, QuoteIdx: q.QuoteIdx, FailureBudgetUsd: q.TONFailureFeeCapUSD, ChangeBudgetUsd: q.TONChangeCapUSD}, 200, "OK")
	original, _ := json.Marshal(q)
	expires := time.UnixMilli(q.ExpiresAt)
	accepted := expires.Add(-time.Second)
	execSQL("INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,?,?,?,?)", q.QuoteIdx, payerID, string(original), expires, accepted)
	execSQL(`INSERT INTO ton_deposit_order(quote_idx,auth_hash,user_signature,order_signature,accepted_at,state,failure_fee_cap_usd,failure_fee_hold_id) SELECT quote_idx,?,?,?,?,?,?,failure_hold_id FROM merchant_ton_fee_quote WHERE quote_idx=?`, r.AuthHash, f.UserSignature, f.OrderSignature, accepted, deposit.Accepted, q.TONFailureFeeCapUSD, q.QuoteIdx)
	execSQL("UPDATE merchant_ton_fee_quote SET active_slot=NULL,expires_at=?,reserved_at=?,accepted_at=? WHERE quote_idx=?", expires, accepted, accepted, q.QuoteIdx)
	execSQL("UPDATE merchant_order SET state='processing',ton_quote_idx=? WHERE id=?", q.QuoteIdx, order)
	history := new(merchantPayerHistory)
	runner := deposit.NewTonExecution(sqlx.NewSqlConnFromDB(s.DB), s.Tx, s.Accounts, history)
	check := func(wantState, wantOutcome string) {
		t.Helper()
		o, e := runner.Step(context.Background(), q.QuoteIdx, deposit.TonBudget{}, nil)
		if e != nil || o.State != deposit.TonReview || o.FailureFeeOutcome != wantOutcome {
			t.Fatal("TON order state", o, e)
		}
		_, raw := call("POST", "/v1/user/merchant-checkout", ticket, map[string]string{"code": share}, 200, "OK")
		var status types.MerchantCheckoutData
		if e = json.Unmarshal(raw, &status); e != nil || status.State != wantState || status.TonFailureOutcome != wantOutcome || status.BalancePaymentAvailable != (wantState == "open") {
			t.Fatal(status, e)
		}
		var held decimal.Decimal
		if e = s.DB.QueryRow("SELECT CAST(held_balance AS CHAR) FROM user_account WHERE user_id=? AND kind='usd_balance'", payerID).Scan(&held); e != nil || held.IsZero() != (wantState == "open") {
			t.Fatal("unexpected retained fees", held, e)
		}
	}
	history.audit = chainassets.TONAuthorizationAudit{AuthHash: r.AuthHash, Status: chainassets.TONAuthorizationSeen, Complete: true, Matches: []chainassets.TONAuthorizationMatch{{PaymentForwarded: true}}}
	check("processing", "")
	history.audit = chainassets.TONAuthorizationAudit{AuthHash: r.AuthHash, Status: chainassets.TONAuthorizationUnused, Complete: true, MasterSeqno: 1, ShardRoot: base64.StdEncoding.EncodeToString(make([]byte, 32)), ShardTime: q.TON.ValidUntil - 1}
	check("processing", "")
	history.audit.ShardTime = q.TON.ValidUntil + 1
	check("open", "not_executed")
	check("open", "not_executed")
}
