//go:build integration

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const wdFreshWallet = "8TvEi1cXCtMdkYdTruvxUNQNqBXyCkeiUMcFBUZYbH9r"

type wdChannel struct{}

func (wdChannel) QuoteWithdrawal(_ context.Context, _ int64, assetID, _, recipient string, _ decimal.Decimal) (chainassets.WithdrawalTerms, error) {
	if assetID == baseusdc.AssetID {
		return chainassets.WithdrawalTerms{Rate: decimal.RequireFromString("0.99"), GasRate: decimal.NewFromInt(10000), NetAtoms: decimal.NewFromInt(5000000), FeeAtoms: decimal.NewFromInt(5000000000000), EstimatedFeeAtoms: decimal.NewFromInt(2500000000000), RateSource: "test_sheet", RateVersion: "proxy", ExpiresAt: time.Now().Add(time.Minute)}, nil
	}
	if assetID == chainassets.BaseSepoliaETH {
		return chainassets.WithdrawalTerms{Rate: decimal.NewFromInt(10000), NetAtoms: decimal.NewFromInt(499730000000000), FeeAtoms: decimal.NewFromInt(270000000000), EstimatedFeeAtoms: decimal.NewFromInt(160000000000), RateSource: "test_sheet", RateVersion: "fixed", ExpiresAt: time.Now().Add(time.Minute)}, nil
	}
	if _, ok := chainassets.SolanaTokenMint(assetID); ok {
		if recipient == wdFreshWallet {
			return chainassets.WithdrawalTerms{Rate: decimal.RequireFromString("0.98"), GasRate: decimal.NewFromInt(100), NetAtoms: decimal.NewFromInt(4897448), FeeAtoms: decimal.NewFromInt(5000), CreateATA: true, FirstReceiptFeeAtoms: decimal.NewFromInt(2000000), RateVersion: "mock", RateSource: "test_sheet", ExpiresAt: time.Now().Add(time.Minute)}, nil
		}
		return chainassets.WithdrawalTerms{Rate: decimal.RequireFromString("0.98"), GasRate: decimal.NewFromInt(100), NetAtoms: decimal.NewFromInt(5101530), FeeAtoms: decimal.NewFromInt(5000), RateVersion: "mock", RateSource: "test_sheet", ExpiresAt: time.Now().Add(time.Minute)}, nil
	}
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
	checkBaseETHPreviewHTTP(t, s, payer, origin, call)
	checkBaseUSDCPreviewHTTP(t, s, payer, origin, call)
	checkNileTRXPreviewHTTP(t, s, payer, origin, call)
	checkTONWithdrawalPreviewHTTP(t, s, payer, origin, call)
	checkTONUSDTWithdrawalHTTP(t, s, payer, origin, call)
	cfg.EnableBaseETH = true
	cfg.BaseETHPreviewTreasury = "0xa59c992aa84657df4ebff6f04e11a1632f6db1fa"
	baseReq := map[string]string{"assetId": chainassets.BaseSepoliaETH, "recipient": "0xecd14f7586f5053cecae148ae26309c2277d86a8", "totalUsd": "5.00"}
	*origin = "https://mini.example.test"
	call("POST", "/v1/user/withdrawals/quote", payer, baseReq, 403, "PERMISSION_DENIED")
	*origin = "https://localhost"
	_, baseRaw := call("POST", "/v1/user/withdrawals/quote", payer, baseReq, 200, "OK")
	var baseOrder types.WithdrawalData
	if err := json.Unmarshal(baseRaw, &baseOrder); err != nil || baseOrder.NetQuantity != "0.00049973" || baseOrder.FeeQuantity != "0.00000027" || baseOrder.EstimatedDebitUsd != "4.99" || baseOrder.FailureFeeRule != withdrawal.BaseETHFeeRule {
		t.Fatal(baseOrder, err)
	}
	basePath := "/v1/user/withdrawals/" + baseOrder.Idx
	call("POST", basePath+"/confirm", payer, nil, 409, "CONFLICT")
	call("POST", basePath+"/confirm", payer, map[string]any{"failureFeeRule": withdrawal.BaseETHFeeRule}, 200, "OK")
	lookup := "chain&businessIdx=" + baseOrder.Idx
	if page := businessHistory(t, call, payer, lookup+"&status=processing"); len(page.Items) != 1 || page.Items[0].AmountUsd != "5.00" {
		t.Fatal("withdrawal processing", page)
	}
	call("POST", basePath+"/cancel", payer, nil, 200, "OK")
	if page := businessHistory(t, call, payer, lookup+"&status=cancelled"); len(page.Items) != 1 || page.Items[0].AssetId != baseOrder.AssetId {
		t.Fatal("cancelled withdrawal", page)
	}
	if page := businessHistory(t, call, payer, lookup+"&status=processing"); len(page.Items) != 0 {
		t.Fatal("stale reservation status", page)
	}
	cfg.EnableBaseETH = false
	cfg.EnableBaseUSDC = true
	baseReq["assetId"] = baseusdc.AssetID
	_, baseRaw = call("POST", "/v1/user/withdrawals/quote", payer, baseReq, 200, "OK")
	var tokenOrder types.WithdrawalData
	if err := json.Unmarshal(baseRaw, &tokenOrder); err != nil || tokenOrder.NetQuantity != "5" || tokenOrder.GasUsdPerCoin != "10000" || tokenOrder.UsdPerCoin != "0.99" || tokenOrder.EstimatedDebitUsd != "4.97" || tokenOrder.FailureFeeRule != withdrawal.BaseUSDCFeeRule {
		t.Fatal(tokenOrder, err)
	}
	tokenPath := "/v1/user/withdrawals/" + tokenOrder.Idx
	call("POST", tokenPath+"/confirm", payer, map[string]string{"failureFeeRule": withdrawal.USDCFailedFeeRule}, 409, "CONFLICT")
	call("POST", tokenPath+"/confirm", payer, map[string]string{"failureFeeRule": withdrawal.BaseUSDCFeeRule}, 200, "OK")
	call("POST", tokenPath+"/cancel", payer, nil, 200, "OK")
	cfg.EnableBaseUSDC = false
	cfg.BaseETHPreviewTreasury = ""

	const path = "/v1/user/withdrawals"
	req := map[string]string{"totalUsd": "5", "recipient": "9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf"}
	*origin = "https://mini.example.test"
	call("POST", path+"/quote", payer, req, 403, "PERMISSION_DENIED")
	*origin = "https://localhost"
	call("GET", "/v1/user/withdrawal-channel", payer, nil, 200, "OK")
	const mint = "2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5"
	testAsset := chainassets.SolanaDevnetTestUSDTPrefix + mint
	tokenReq := map[string]string{"totalUsd": "5", "recipient": req["recipient"], "assetId": chainassets.SolanaDevnetUSDC}
	call("POST", path+"/quote", payer, tokenReq, 503, "SERVICE_UNAVAILABLE")
	tokenReq["assetId"] = testAsset
	call("POST", path+"/quote", payer, tokenReq, 400, "INVALID_ARGUMENT")
	cfg.TestUSDTMint = mint
	_, rawChannel := call("GET", "/v1/user/withdrawal-channel", payer, nil, 200, "OK")
	var channel types.WithdrawalChannelData
	if e := json.Unmarshal(rawChannel, &channel); e != nil || channel.TestUsdtAssetId != testAsset || channel.UsdcEnabled {
		t.Fatal(channel, e)
	}
	tokenReq["assetId"] = chainassets.SolanaDevnetTestUSDTPrefix + req["recipient"]
	call("POST", path+"/quote", payer, tokenReq, 400, "INVALID_ARGUMENT")
	cfg.EnableUSDC = true
	for _, item := range []struct{ asset, rule string }{
		{chainassets.SolanaDevnetUSDC, withdrawal.USDCFailedFeeRule},
		{testAsset, withdrawal.TestUSDTFailedFeeRule},
	} {
		tokenReq["assetId"], tokenReq["recipient"] = item.asset, wdFreshWallet
		_, first := call("POST", path+"/quote", payer, tokenReq, 200, "OK")
		var fresh types.WithdrawalData
		if err := json.Unmarshal(first, &fresh); err != nil || fresh.FirstReceiptFeeUsd != "0.2" || fresh.NetQuantity != "4.897448" {
			t.Fatal("incorrect first receipt terms", string(first), err)
		}
		tokenReq["recipient"] = req["recipient"]
		_, quoted := call("POST", path+"/quote", payer, tokenReq, 200, "OK")
		var tokenOrder types.WithdrawalData
		if e = json.Unmarshal(quoted, &tokenOrder); e != nil || tokenOrder.AssetId != item.asset || tokenOrder.FirstReceiptFeeUsd != "" || tokenOrder.NetQuantity != "5.10153" || tokenOrder.FeeUsd != "0.0005" || tokenOrder.GasUsdPerCoin != "100" || tokenOrder.FailureFeeRule != item.rule {
			t.Fatal(tokenOrder, e)
		}
		tokenPath := path + "/" + tokenOrder.Idx
		call("POST", tokenPath+"/confirm", payer, map[string]string{"failureFeeRule": withdrawal.FailedFeeRule}, 409, "CONFLICT")
		call("POST", tokenPath+"/confirm", payer, map[string]string{"failureFeeRule": item.rule}, 200, "OK")
		call("POST", tokenPath+"/cancel", payer, nil, 200, "OK")
	}
	_, raw := call("POST", path+"/quote", payer, req, 200, "OK")
	var order types.WithdrawalData
	if e = json.Unmarshal(raw, &order); e != nil || order.Idx == "" || order.Status != withdrawal.Quoted || order.NetQuantity != "0.049995" || order.FeeUsd != "0.0005" {
		t.Fatal(order, e)
	}
	orderPath := path + "/" + order.Idx
	payerClaims, _, e := s.Tokens.Parse(payer)
	if e != nil {
		t.Fatal(e)
	}
	central, _, e := s.Tokens.Issue(id, payerClaims.AuthVersion)
	if e != nil {
		t.Fatal(e)
	}
	*origin = "https://mini.example.test"
	call("POST", orderPath+"/confirm", central, map[string]string{"failureFeeRule": withdrawal.FailedFeeRule}, 403, "PERMISSION_DENIED")
	call("POST", orderPath+"/cancel", central, nil, 403, "PERMISSION_DENIED")
	_, raw = call("GET", orderPath, central, nil, 200, "OK")
	if e = json.Unmarshal(raw, &order); e != nil || order.Status != withdrawal.Quoted {
		t.Fatal("central request changed quoted withdrawal", e)
	}

	*origin = "https://localhost"
	call("POST", orderPath+"/confirm", payer, nil, 409, "CONFLICT")
	changeRestriction(t, call, admin, idx, "withdrawal", "restrict")
	call("POST", orderPath+"/confirm", payer, map[string]string{"failureFeeRule": withdrawal.FailedFeeRule}, 423, "TRANSACTION_RESTRICTED")
	changeRestriction(t, call, admin, idx, "withdrawal", "restore")
	for i := range 2 {
		if i == 1 {
			changeRestriction(t, call, admin, idx, "withdrawal", "restrict")
		}
		_, raw = call("POST", orderPath+"/confirm", payer, map[string]string{"failureFeeRule": withdrawal.FailedFeeRule}, 200, "OK")
		if e = json.Unmarshal(raw, &order); e != nil || order.Status != withdrawal.PendingReview {
			t.Fatal(order, e)
		}
	}
	changeRestriction(t, call, admin, idx, "withdrawal", "restore")
	*origin = "https://mini.example.test"
	call("POST", orderPath+"/cancel", central, nil, 403, "PERMISSION_DENIED")
	_, raw = call("GET", orderPath, central, nil, 200, "OK")
	if e = json.Unmarshal(raw, &order); e != nil || order.Status != withdrawal.PendingReview {
		t.Fatal("central request released pending withdrawal", e)
	}
	call("GET", path, central, nil, 200, "OK")
	const queue = "/v1/admin/withdrawals"
	call("GET", queue, merchant, nil, 401, "UNAUTHENTICATED")
	_, raw = call("GET", queue, admin, nil, 200, "OK")
	if d := readWorkbench(t, call, admin, "?scope=review&sort=newest"); len(d.Items) == 0 || d.Items[0].Kind != "withdrawal" || d.Items[0].Idx != order.Idx || d.Items[0].UserIdx != idx {
		t.Fatal("missing withdrawal", d)
	}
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
	// Seed the verified failure boundary in this HTTP database. The recovery
	// integration suite verifies how actual chain evidence creates this state.
	*origin = "https://localhost"
	_, raw = call("POST", path+"/quote", payer, req, 200, "OK")
	if e = json.Unmarshal(raw, &order); e != nil {
		t.Fatal(e)
	}
	oc, _ := idcodec.New(s.Config.IDSecret, idcodec.Withdrawal)
	orderID, e := oc.Decode(order.Idx)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.DB.Exec("UPDATE usd_withdrawal SET usd_per_coin=4000,net_atoms=1245000 WHERE id=?", orderID); e != nil {
		t.Fatal(e)
	}
	orderPath = path + "/" + order.Idx
	call("POST", orderPath+"/confirm", payer, map[string]string{"failureFeeRule": withdrawal.FailedFeeRule}, 200, "OK")
	record, e := s.Withdrawals.Detail(context.Background(), id, orderID)
	if e != nil {
		t.Fatal(e)
	}
	e = s.Tx.TransactCtx(context.Background(), func(ctx context.Context, tx sqlx.Session) error {
		if _, e := s.Accounts.Release(ctx, tx, record.HoldId.Int64, accounts.HoldNotExecuted); e != nil {
			return e
		}
		feeHold, e := s.Accounts.Hold(ctx, tx, account.HoldRequest{UserID: id, BusinessType: account.BusinessWithdrawalFee, BusinessID: orderID, Amount: decimal.RequireFromString("0.02")})
		if e != nil {
			return e
		}
		const sig = "4XiXjhvMfwj9v1TLZaheorDWX35DN12mhFYoa6sGKom2t9ptgkzw1ioQ2K5ayzFqsM9s3GfLZxyDZHGjFs4R2eWy"
		p, e := tx.ExecCtx(ctx, "INSERT INTO solana_payout(request_key,sender,recipient,lamports,blockhash,last_valid_height,message_hash,signature,state,recovery_state) VALUES('http-failed-fixture',?,?,?,'test',1,REPEAT('a',64),?,'failed','failed')", record.Sender, record.Recipient, record.NetAtoms.String(), sig)
		if e != nil {
			return e
		}
		pid, e := p.LastInsertId()
		if e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET solana_payout_id=?,tx_signature=?,status='failure_review',failure_slot=100,failure_fee_atoms=5000,failure_evidence='{}',failure_fee_hold_id=? WHERE id=?", pid, sig, feeHold, orderID)
		return e
	})
	if e != nil {
		t.Fatal(e)
	}
	*origin = "https://mini.example.test"
	_, raw = call("GET", orderPath, central, nil, 200, "OK")
	if e = json.Unmarshal(raw, &order); e != nil || order.FailureReturnedUsd != "4.98" || order.FailureHeldUsd != "0.02" || order.FailureUserFeeUsd != "0.00" {
		t.Fatal(order, e)
	}
	// The business ID exposed by each ledger view must resolve to this same
	// owner-scoped withdrawal, even when the fee has its own hold and voucher.
	_, raw = call("GET", "/v1/user/account-entries?kind=usd_balance", central, nil, 200, "OK")
	var entries types.AccountEntriesData
	if e = json.Unmarshal(raw, &entries); e != nil {
		t.Fatal(e)
	}
	for _, business := range []account.BusinessType{account.BusinessWithdrawal, account.BusinessWithdrawalFee} {
		if !slices.ContainsFunc(entries.Entries, func(entry types.AccountEntry) bool {
			return entry.BusinessType == string(business) && entry.BusinessIdx == order.Idx
		}) {
			t.Fatalf("missing %s statement reference to %s", business, order.Idx)
		}
	}
	_, raw = call("GET", "/v1/user/account-holds?status=held", central, nil, 200, "OK")
	var holds types.AccountHoldsData
	if e = json.Unmarshal(raw, &holds); e != nil {
		t.Fatal(e)
	}
	if !slices.ContainsFunc(holds.Holds, func(hold types.AccountHold) bool {
		return hold.BusinessType == string(account.BusinessWithdrawalFee) && hold.BusinessIdx == order.Idx
	}) {
		t.Fatal("missing withdrawal fee hold reference")
	}
	otherUser, e := s.Users.ResolveOrCreateVerifiedEmail(context.Background(), normalizedEmail(t, "withdrawal-observer@example.test"))
	if e != nil {
		t.Fatal(e)
	}
	otherToken, _, e := s.Tokens.Issue(otherUser.User.Id, otherUser.User.AuthVersion)
	if e != nil {
		t.Fatal(e)
	}
	call("GET", path+"/"+order.Idx, otherToken, nil, 404, "NOT_FOUND")
	_, raw = call("GET", queue, admin, nil, 200, "OK")
	if e = json.Unmarshal(raw, &items); e != nil || len(items.Items) != 1 || items.Items[0].Order.Status != withdrawal.FailureReview {
		t.Fatal(items, e)
	}
	_, raw = call("GET", queue+"?focusIdx="+order.Idx, admin, nil, 200, "OK")
	if json.Unmarshal(raw, &items) != nil || len(items.Items) != 1 || items.Items[0].Order.Idx != order.Idx {
		t.Fatal("focused withdrawal", items)
	}
	if d := readWorkbench(t, call, admin, "?scope=review&sort=newest"); len(d.Items) == 0 || d.Items[0].State != withdrawal.FailureReview || d.Items[0].Idx != order.Idx {
		t.Fatal("withdrawal fee review", d)
	}
	if list := readReviews(t, call, admin, "?scope=withdrawal"); len(list) != 1 || list[0].Idx != order.Idx || list[0].Reference != order.TxSignature || list[0].State != withdrawal.FailureReview || list[0].HeldUsd != "0.02" || list[0].AmountUsd != order.TotalUsd || list[0].Recipient != order.Recipient {
		t.Fatal("review remaining fee", list)
	}
	resolve := queue + "/" + order.Idx + "/review"
	decision := map[string]string{"decision": withdrawal.OrdinaryFailure, "reason": "checked original signature"}
	call("POST", resolve, payer, decision, 401, "UNAUTHENTICATED")
	call("POST", resolve, merchant, decision, 401, "UNAUTHENTICATED")
	if _, e = s.DB.Exec("ALTER TABLE backoffice_audit ADD CONSTRAINT wd_failure_audit_fault CHECK (action <> 'settle_withdrawal_failure')"); e != nil {
		t.Fatal(e)
	}
	call("POST", resolve, admin, decision, 500, "INTERNAL_ERROR")
	_, raw = call("GET", orderPath, payer, nil, 200, "OK")
	if e = json.Unmarshal(raw, &order); e != nil || order.Status != withdrawal.FailureReview || order.FailureHeldUsd != "0.02" {
		t.Fatal(order, e)
	}
	if _, e = s.DB.Exec("ALTER TABLE backoffice_audit DROP CHECK wd_failure_audit_fault"); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		_, raw = call("POST", resolve, admin, decision, 200, "OK")
		if e = json.Unmarshal(raw, &order); e != nil || order.Status != withdrawal.Failed || order.FailureUserFeeUsd != "0.02" || order.FailurePlatformCostUsd != "0" || order.FailureHeldUsd != "0.00" {
			t.Fatal(order, e)
		}
	}
	if e = s.DB.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action='settle_withdrawal_failure' AND after_value='ordinary_failure'").Scan(&count); e != nil || count != 1 {
		t.Fatal("failure audit", count, e)
	}
	if list := readReviews(t, call, admin, "?scope=withdrawal&view=history"); len(list) != 2 || list[0].Idx != order.Idx || list[0].Reference != order.TxSignature || list[0].After != withdrawal.OrdinaryFailure || list[0].State != withdrawal.Failed || list[1].After != withdrawal.Rejected {
		t.Fatal("withdrawal decision history", list)
	}

}
