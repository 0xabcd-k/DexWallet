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
func checkUnsentMerchantTON(t *testing.T, s *shared.ServiceContext, payerID, sourceID int64, ticket, other string, call orderHTTPCall, combined bool) {
	t.Helper()
	file, share, number := "ton-merchant-payment.json", "ad6c1d607f58472a9035436fc48fea48", "ton-history"
	if combined {
		file, share, number = "ton-combined-signing.json", "1e081aa31cf14e95bf08bd501dcec5b2", "ton-combined-history"
	}
	data, err := os.ReadFile("../../../logic/chainreceipt/testdata/" + file)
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
	const prefix = "/v1/user/merchant-checkout/"
	order := execSQL(`INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) SELECT merchant_id,?,merchant_name,title,amount_usd,15,methods,?,pay_url,'open',UTC_TIMESTAMP()+INTERVAL 15 MINUTE FROM merchant_order WHERE id=?`, number, share, sourceID)
	reserve := func(idx, principal, chain string, status int, code string) {
		t.Helper()
		temp := time.Now().Add(time.Minute)
		offer := chainassets.MerchantTONPreview{OrderIdx: q.MerchantOrderIdx, AmountUSD: chain, FailureBudgetUSD: q.TONFailureFeeCapUSD, ChangeBudgetUSD: q.TONChangeCapUSD, ExpiresAt: temp.UnixMilli()}
		if combined && idx == q.QuoteIdx {
			offer.Execution = &q
		}
		snapshot, _ := json.Marshal(offer)
		req := types.MerchantTonReserveRequest{ShareToken: share, QuoteIdx: idx, BalanceUsd: principal, FailureBudgetUsd: q.TONFailureFeeCapUSD, ChangeBudgetUsd: q.TONChangeCapUSD}
		if principal == "" {
			principal = "0"
		}
		execSQL("INSERT INTO merchant_ton_fee_quote(quote_idx,order_id,payer_id,snapshot_json,expires_at,combined_balance_usd) VALUES(?,?,?,?,?,?)", idx, order, payerID, string(snapshot), temp, principal)
		if combined {
			wrong := req
			wrong.BalanceUsd = ""
			call("POST", prefix+"reserve-ton-fees", ticket, wrong, 409, "CONFLICT")
			wrong.BalanceUsd = "0.01"
			call("POST", prefix+"reserve-ton-fees", ticket, wrong, 409, "CONFLICT")
		}
		for range 2 {
			call("POST", prefix+"reserve-ton-fees", ticket, req, status, code)
		}
	}
	if combined {
		execSQL("UPDATE merchant_order SET methods='balance,combined' WHERE id=?", order)
		assertReservation := func(state, held string) {
			t.Helper()
			var actual string
			var frozen decimal.Decimal
			if e := s.DB.QueryRow("SELECT m.state,a.held_balance FROM merchant_order m JOIN user_account a ON a.user_id=? AND a.kind='usd_balance' WHERE m.id=?", payerID, order).Scan(&actual, &frozen); e != nil || actual != state || frozen.StringFixed(2) != held {
				t.Fatal("TON reservation", actual, frozen, e)
			}
		}
		// The last hold fails. Neither the principal, the failure fee nor the order lock may survive.
		reserve("729638186762430a89d27b88c25747c7", "8.00", "4.50", 422, "INSUFFICIENT_BALANCE")
		assertReservation("open", "0.00")
		for i, idx := range []string{"e1be452c67b0405d9b592ef6f950c0c7", "eedf348394c24f39a4d3ded96ab4c549"} {
			reserve(idx, q.CombinedBalanceUSD, q.TargetUSD, 200, "OK")
			assertReservation("processing", "5.28")
			for _, viewer := range []string{ticket, other} {
				_, raw := call("POST", "/v1/user/merchant-checkout", viewer, map[string]string{"code": share}, 200, "OK")
				var status types.MerchantCheckoutData
				if e := json.Unmarshal(raw, &status); e != nil || status.State != "processing" || status.BalancePaymentAvailable {
					t.Fatal(status, e)
				}
				if viewer == ticket {
					if status.CombinedTonReservedQuoteIdx != idx || status.CombinedTonBalanceUsd != "3.00" {
						t.Fatal("missing original TON split", status)
					}
				} else if status.CombinedTonReservedQuoteIdx != "" || status.CombinedTonBalanceUsd != "" {
					t.Fatal("another payer can see this TON split", status)
				}
			}
			call("POST", prefix+"prepare-combined-ton-signing", other, map[string]string{"shareToken": share, "quoteIdx": idx}, 404, "NOT_FOUND")
			if i == 0 {
				for range 2 {
					call("POST", prefix+"release-ton-fees", ticket, map[string]string{"shareToken": share, "quoteIdx": idx}, 200, "OK")
				}
			} else {
				execSQL("UPDATE merchant_ton_fee_quote SET reserved_at=UTC_TIMESTAMP(3)-INTERVAL 2 SECOND,expires_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND WHERE quote_idx=?", idx)
				if expired, e := s.Backoffice.ExpireMerchantTONFees(context.Background()); e != nil || !expired {
					t.Fatal(expired, e)
				}
			}
			assertReservation("open", "0.00")
		}
	}
	// Restore an accepted W5 request after going through the real reservation API.
	reserve(q.QuoteIdx, q.CombinedBalanceUSD, q.TargetUSD, 200, "OK")
	original, _ := json.Marshal(q)
	expires := time.UnixMilli(q.ExpiresAt)
	accepted := expires.Add(-time.Second)
	execSQL("INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,?,?,?,?)", q.QuoteIdx, payerID, string(original), expires, accepted)
	execSQL(`INSERT INTO ton_deposit_order(quote_idx,auth_hash,user_signature,order_signature,accepted_at,state,failure_fee_cap_usd,failure_fee_hold_id) SELECT quote_idx,?,?,?,?,?,?,failure_hold_id FROM merchant_ton_fee_quote WHERE quote_idx=?`, r.AuthHash, f.UserSignature, f.OrderSignature, accepted, deposit.Accepted, q.TONFailureFeeCapUSD, q.QuoteIdx)
	execSQL("UPDATE merchant_ton_fee_quote SET active_slot=NULL,expires_at=?,reserved_at=?,accepted_at=? WHERE quote_idx=?", expires, accepted, accepted, q.QuoteIdx)
	execSQL("UPDATE merchant_order SET state='processing',ton_quote_idx=? WHERE id=?", q.QuoteIdx, order)
	call("POST", prefix+"release-ton-fees", ticket, map[string]string{"shareToken": share, "quoteIdx": q.QuoteIdx}, 409, "CONFLICT")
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
	if combined {
		checkCombinedTONRefund(t, s, share, ticket, other, q, call)
	}
}
