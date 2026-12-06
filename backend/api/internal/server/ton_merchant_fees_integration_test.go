//go:build integration

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/session"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func checkTONMerchantFeeReservations(t *testing.T, s *shared.ServiceContext, other string, origin *string, call orderHTTPCall) {
	t.Helper()
	const wallet = "0:a393a594688a53f6138d88f3447a8991093cc387f0463d0acd955289fadbef7a"
	const platform = "0:100769e6dae579cfbc5ca1637c88d6c83a6c2195b3e571f1e35f20b45b2fa4d0"
	const prefix = "/v1/user/merchant-checkout/"
	ctx := context.Background()
	u, err := s.Users.ResolveOrCreateVerifiedEmail(ctx, normalizedEmail(t, "ton-fee-payer@example.com"))
	if err != nil {
		t.Fatal(err)
	}
	actor := user.Actor{UserID: u.User.Id, AuthVersion: u.User.AuthVersion}
	ticket, _, err := s.Tokens.IssueForClient(actor.UserID, actor.AuthVersion, session.TestAppClient)
	if err != nil {
		t.Fatal(err)
	}
	if err = testRun.Record("redis", s.RedisKey("user", fmt.Sprint(actor.UserID))); err != nil {
		t.Fatal(err)
	}
	url := os.Getenv("DEXWALLET_TEST_TON_EMULATOR")
	if url == "" {
		url = "https://testnet.tonapi.io"
	}
	now := time.Now().Unix()
	chain, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: url}}, DepositQuotes: &chainassets.DepositQuoteConfig{
		Version: "ton-fee-test", AsOf: now - 1, ValidUntil: now + 600, TONNative: &chainassets.TONDepositFeeConfig{PlatformWallet: platform, TonAPIURL: url},
		Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: "1250", EstimatedGas: "0.001"}}}}, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	prior, oldOrigin := s.ChainAssets, *origin
	defer func() { s.ChainAssets = prior; *origin = oldOrigin }()
	s.ChainAssets = chain
	*origin = httpapi.TestAppOrigin
	var orderID int64
	var share, closed string
	if err = s.DB.QueryRow("SELECT id,share_token FROM merchant_order WHERE order_no='shop-001'").Scan(&orderID, &share); err != nil {
		t.Fatal(err)
	}
	if err = s.DB.QueryRow("SELECT share_token FROM merchant_order WHERE order_no='close-test'").Scan(&closed); err != nil {
		t.Fatal(err)
	}
	order, err := s.Backoffice.Idx(backoffice.OrderRealm, orderID)
	if err != nil {
		t.Fatal(err)
	}
	balances := func() (available, held decimal.Decimal) {
		t.Helper()
		if err := s.DB.QueryRow("SELECT COALESCE(SUM(balance),0),COALESCE(SUM(held_balance),0) FROM user_account WHERE user_id=? AND kind='usd_balance'", actor.UserID).Scan(&available, &held); err != nil {
			t.Fatal(err)
		}
		return
	}
	fund := func(id int64, usd string) {
		t.Helper()
		amount := decimal.RequireFromString(usd)
		err := s.Tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
			_, e := s.Accounts.Post(ctx, tx, account.Posting{Source: account.Source{Type: account.BusinessDeposit, ID: id, Action: account.ActionPost}, Entries: []account.Entry{account.Credit(actor.UserID, am.KindUSD, amount), {System: account.SystemUSDClearing, Side: account.SideDebit, Amount: amount}}})
			return e
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	live := os.Getenv("DEXWALLET_TEST_TON_MERCHANT_PREVIEW") == "1"
	preview := func() types.MerchantTonPreviewData {
		t.Helper()
		_, raw := call("POST", prefix+"preview-ton", ticket, map[string]any{"shareToken": share, "walletAddress": wallet, "includeFeeOffer": true}, 200, "OK")
		var q types.MerchantTonPreviewData
		if err := json.Unmarshal(raw, &q); err != nil || q.ChangeBudgetTon == "" || q.OrderIdx != order {
			t.Fatal(q, err)
		}
		return q
	}
	if live {
		q := preview()
		if !q.InsufficientUsd || q.QuoteIdx != "" {
			t.Fatal("unfunded offer", q)
		}
	}
	fund(9700001, "2.00")
	var serial int
	makeOffer := func(failure, change string) types.MerchantTonReserveRequest {
		t.Helper()
		serial++
		idx := fmt.Sprintf("%032x", serial)
		q := chainassets.MerchantTONPreview{OrderIdx: order, WalletAddress: wallet, AmountUSD: "12.50", FailureBudgetUSD: failure, ChangeBudgetUSD: change, ExpiresAt: time.Now().Add(time.Minute).UnixMilli()}
		snapshot, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.DB.Exec("INSERT INTO merchant_ton_fee_quote(quote_idx,order_id,payer_id,snapshot_json,expires_at) VALUES(?,?,?,?,?)", idx, orderID, actor.UserID, string(snapshot), time.UnixMilli(q.ExpiresAt)); err != nil {
			t.Fatal(err)
		}
		return types.MerchantTonReserveRequest{ShareToken: share, QuoteIdx: idx, FailureBudgetUsd: failure, ChangeBudgetUsd: change}
	}
	req := makeOffer("1.53", "0.69")
	call("POST", prefix+"reserve-ton-fees", ticket, req, 422, "INSUFFICIENT_BALANCE")
	a, h := balances()
	if a.String() != "2" || !h.IsZero() {
		t.Fatal("partial hold survived", a, h)
	}
	fund(9700002, "8.00")
	if live {
		q := preview()
		if q.InsufficientUsd || q.QuoteIdx == "" {
			t.Fatal("funded offer missing", q)
		}
		req = types.MerchantTonReserveRequest{ShareToken: share, QuoteIdx: q.QuoteIdx, FailureBudgetUsd: q.FailureBudgetUsd, ChangeBudgetUsd: q.ChangeBudgetUsd}
		t.Logf("TON fee offer: rate=%s main=%s TON / %s USD change=%s TON / %s USD", q.UsdPerTon, q.GasBudgetTon, q.FailureBudgetUsd, q.ChangeBudgetTon, q.ChangeBudgetUsd)
	}
	bad := req
	bad.ChangeBudgetUsd = "9.99"
	call("POST", prefix+"reserve-ton-fees", ticket, bad, 409, "CONFLICT")
	bad = req
	bad.FailureBudgetUsd = "8.99"
	call("POST", prefix+"reserve-ton-fees", ticket, bad, 409, "CONFLICT")
	bad = req
	bad.ShareToken = closed
	call("POST", prefix+"reserve-ton-fees", ticket, bad, 404, "NOT_FOUND")
	call("POST", prefix+"reserve-ton-fees", other, req, 404, "NOT_FOUND")
	total := decimal.RequireFromString(req.FailureBudgetUsd).Add(decimal.RequireFromString(req.ChangeBudgetUsd))
	// Race the normal service entry, then replay through HTTP.
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, e := s.Backoffice.ReserveMerchantTONFees(ctx, chain, actor, share, req.QuoteIdx, backoffice.TONFeeConsent{FailureUSD: req.FailureBudgetUsd, ChangeUSD: req.ChangeBudgetUsd})
			results <- e
		}()
	}
	for range 2 {
		if e := <-results; e != nil {
			t.Fatal(e)
		}
	}
	_, raw := call("POST", prefix+"reserve-ton-fees", ticket, req, 200, "OK")
	var state types.MerchantTonFeeStateData
	if err = json.Unmarshal(raw, &state); err != nil || state.State != "reserved" {
		t.Fatal(state, err)
	}
	a, h = balances()
	if !h.Equal(total) || !a.Add(h).Equal(decimal.NewFromInt(10)) {
		t.Fatal("duplicate or missing reserve", a, h)
	}
	second := makeOffer("0.00", "0.00")
	call("POST", prefix+"reserve-ton-fees", ticket, second, 409, "CONFLICT")
	cancel := types.MerchantTonReleaseRequest{ShareToken: share, QuoteIdx: req.QuoteIdx}
	call("POST", prefix+"release-ton-fees", other, cancel, 404, "NOT_FOUND")
	for range 2 {
		call("POST", prefix+"release-ton-fees", ticket, cancel, 200, "OK")
	}
	_, raw = call("POST", prefix+"reserve-ton-fees", ticket, req, 200, "OK")
	if err = json.Unmarshal(raw, &state); err != nil || state.State != "released" {
		t.Fatal(state, err)
	}
	a, h = balances()
	if a.String() != "10" || !h.IsZero() {
		t.Fatal("release", a, h)
	}
	// A zero-dollar grant is recorded without monetary holds.
	call("POST", prefix+"reserve-ton-fees", ticket, second, 200, "OK")
	var holds int
	if err = s.DB.QueryRow("SELECT COUNT(failure_hold_id)+COUNT(change_hold_id) FROM merchant_ton_fee_quote WHERE quote_idx=?", second.QuoteIdx).Scan(&holds); err != nil || holds != 0 {
		t.Fatal(holds, err)
	}
	call("POST", prefix+"release-ton-fees", ticket, types.MerchantTonReleaseRequest{ShareToken: share, QuoteIdx: second.QuoteIdx}, 200, "OK")
	due := makeOffer("1.00", "0.35")
	call("POST", prefix+"reserve-ton-fees", ticket, due, 200, "OK")
	if _, err = s.DB.Exec("UPDATE merchant_ton_fee_quote SET reserved_at=UTC_TIMESTAMP(3)-INTERVAL 2 SECOND,expires_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND WHERE quote_idx=?", due.QuoteIdx); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		work, err := s.Backoffice.ExpireMerchantTONFees(ctx)
		if err != nil || work != want {
			t.Fatal(work, err)
		}
	}
	a, h = balances()
	if a.String() != "10" || !h.IsZero() {
		t.Fatal("expiry did not restore both fees", a, h)
	}
}
