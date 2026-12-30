//go:build integration

package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type independentTONNode struct {
	*chainassets.Service
	evidence chainassets.TONEvidence
	checked  int64
}

func (n *independentTONNode) ReadTONEvidence(context.Context, string, string, string, string) (chainassets.TONEvidence, error) {
	return n.evidence, nil
}

var refundPreflight = errors.New("test stops before signing")

func (n *independentTONNode) CheckMerchantReturn(_ context.Context, q chainassets.DepositPreview, due int64, _ chainassets.TONDepositFeeConfig, _ *chainassets.TONMerchantReturn) (chainassets.TONMerchantReturn, error) {
	if q.IndependentTONReturnNano != due || q.TONChangeBudget != "0.0008" {
		return chainassets.TONMerchantReturn{}, errors.New("refund reused payment budget")
	}
	n.checked = due
	return chainassets.TONMerchantReturn{}, refundPreflight
}

// Build a separate external transfer from recorded TON Center data. No network calls.
func modeledTONReturn(t *testing.T, hash, memo string, at int64) chainassets.TONEvidence {
	t.Helper()
	data, err := os.ReadFile("../../../logic/chainreceipt/testdata/ton-native.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct{ Evidence chainassets.TONEvidence }
	if err = json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	cell, err := wallet.CreateCommentCell(memo)
	if err != nil {
		t.Fatal(err)
	}
	comment := map[string]string{"hash": base64.StdEncoding.EncodeToString(cell.Hash()), "body": base64.StdEncoding.EncodeToString(cell.ToBOC())}
	update := func(raw *json.RawMessage, key string, change func(map[string]any)) {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(*raw, &doc); err != nil {
			t.Fatal(err)
		}
		var rows []map[string]any
		if err := json.Unmarshal(doc[key], &rows); err != nil {
			t.Fatal(err)
		}
		change(rows[0])
		*raw, err = json.Marshal(map[string][]map[string]any{key: rows})
		if err != nil {
			t.Fatal(err)
		}
	}
	update(&f.Evidence.Transaction, "transactions", func(m map[string]any) {
		m["now"], m["hash"] = at, hash
		m["in_msg"].(map[string]any)["message_content"] = comment
	})
	update(&f.Evidence.Parent, "transactions", func(m map[string]any) {
		m["now"] = at
		in := m["in_msg"].(map[string]any)
		in["source"], in["value"], in["created_lt"] = nil, nil, nil
		m["out_msgs"].([]any)[0].(map[string]any)["message_content"] = comment
	})
	update(&f.Evidence.Block, "blocks", func(m map[string]any) { m["gen_utime"] = strconv.FormatInt(at, 10) })
	return f.Evidence
}

func checkCombinedTONRefund(t *testing.T, s *shared.ServiceContext, share, ticket, other string, q chainassets.DepositPreview, call orderHTTPCall) {
	t.Helper()
	const prefix = "/v1/user/merchant-checkout/"
	ctx := context.Background()
	n := &independentTONNode{Service: s.ChainAssets}
	conn := sqlx.NewSqlConnFromDB(s.DB)
	service := chainreceipt.NewTON(conn, s.Tx, n)
	worker := deposit.NewTonExecution(conn, s.Tx, s.Accounts, nil)
	req := chainreceipt.TONReturnReview{QuoteIdx: q.QuoteIdx, Hash: strings.Repeat("2", 64), AmountNano: 10000000, FeeCapNano: 800000, Responsibility: bm.CombinedReturnPayer, Reviewer: "fixture", Reason: "独立付款", ApproveUntil: time.Now().Add(time.Minute).Unix()}
	at := time.Now().Unix() + 2
	memo := "dexwallet:merchant:" + q.MerchantOrderIdx + ":" + q.QuoteIdx
	for _, e := range []chainassets.TONEvidence{modeledTONReturn(t, req.Hash, memo, at-60), modeledTONReturn(t, req.Hash, memo+"0", at)} {
		n.evidence = e
		if _, err := service.ReviewCombinedReturn(ctx, req); !errors.Is(err, chainreceipt.ErrReceiveMismatch) {
			t.Fatal("unbound independent receipt", err)
		}
	}
	n.evidence = modeledTONReturn(t, req.Hash, memo, at)
	idx, err := service.ReviewCombinedReturn(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if again, e := service.ReviewCombinedReturn(ctx, req); e != nil || again != idx {
		t.Fatal("duplicate independent return", e)
	}
	bounds := deposit.TonBudget{Sender: q.WalletAddress, Recipient: q.FeePayer, MaxGrossNano: req.AmountNano, MaxFeeNano: req.FeeCapNano}
	check := func(quote string) error {
		_, e := worker.StepMerchantReturn(ctx, n, quote, chainassets.TONDepositFeeConfig{}, bounds, nil)
		return e
	}
	if check(idx) == nil || n.checked != 0 {
		t.Fatal("refund before consent")
	}
	list := func(token string) []types.CombinedTonReturnData {
		_, raw := call("POST", prefix+"combined-ton-returns", token, map[string]string{"shareToken": share}, 200, "OK")
		var data types.CombinedTonReturnsData
		if err := json.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		return data.Items
	}
	if len(list(other)) != 0 {
		t.Fatal("refund disclosed to another payer")
	}
	if rows := list(ticket); len(rows) != 1 || rows[0].Authorized || rows[0].FeeCapUsd != "1.00" || rows[0].RefundAddress != q.WalletAddress {
		t.Fatal(rows)
	}
	authorize := prefix + "authorize-combined-ton-return"
	a := types.CombinedTonReturnRequest{ShareToken: share, IncomingHash: req.Hash, FeeQuoteIdx: idx, FeeCapUsd: "0.99", FeeRule: "cumulative_v1"}
	call("POST", authorize, ticket, a, 409, "CONFLICT")
	a.FeeCapUsd = "1.00"
	call("POST", authorize, other, a, 404, "NOT_FOUND")
	for range 2 {
		call("POST", authorize, ticket, a, 200, "OK")
	}
	if err = check(idx); !errors.Is(err, refundPreflight) || n.checked != req.AmountNano {
		t.Fatal("full refund preflight", n.checked, err)
	}
	req.Responsibility = bm.CombinedReturnPlatform
	if _, err = service.ReviewCombinedReturn(ctx, req); !errors.Is(err, chainreceipt.ErrReceiveConflict) {
		t.Fatal("changed liability", err)
	}
	req.Hash = strings.Repeat("3", 64)
	n.evidence = modeledTONReturn(t, req.Hash, memo, at)
	idx, err = service.ReviewCombinedReturn(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err = check(idx); !errors.Is(err, refundPreflight) {
		t.Fatal("platform refund", err)
	}
	if rows := list(ticket); len(rows) != 2 || !rows[0].Authorized || !rows[1].Authorized || rows[0].FeeCapUsd != "0.00" {
		t.Fatal(rows)
	}
	checkReturnHistory(t, call, ticket, other, share, q.CombinedBalanceUSD, 2, 0)
	req.Hash = strings.Repeat("4", 64)
	req.Responsibility = bm.CombinedReturnPayer
	req.FeeCapNano = 8000000
	n.evidence = modeledTONReturn(t, req.Hash, memo, at)
	idx, err = service.ReviewCombinedReturn(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	a.IncomingHash, a.FeeQuoteIdx, a.FeeCapUsd = req.Hash, idx, "10.00"
	call("POST", authorize, ticket, a, 422, "INSUFFICIENT_BALANCE")
	if _, err = s.DB.Exec("UPDATE merchant_ton_fee_quote SET expires_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND WHERE quote_idx=?", idx); err != nil {
		t.Fatal(err)
	}
	req.FeeCapNano = 800000
	next, err := service.ReviewCombinedReturn(ctx, req)
	if err != nil || next == idx {
		t.Fatal("expired fee quote not replaced", next, err)
	}
	call("POST", authorize, ticket, a, 404, "NOT_FOUND")
	var exact bool
	if err = s.DB.QueryRow("SELECT COUNT(*)=1 AND SUM(amount)=1.00 FROM account_hold WHERE business_type='combined_ton_return'").Scan(&exact); err != nil || !exact {
		t.Fatal("unexpected refund holds", err)
	}
}
