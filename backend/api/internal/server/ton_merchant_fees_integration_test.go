//go:build integration

package server

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/session"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/ton/wallet"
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
	independentUSDT := os.Getenv("DEXWALLET_TEST_COMBINED_TON_USDT_INDEPENDENT") == "1"
	independentTON := os.Getenv("DEXWALLET_TEST_COMBINED_TON_INDEPENDENT") == "1"
	independent := independentUSDT || independentTON
	combinedReturn := os.Getenv("DEXWALLET_TEST_COMBINED_TON_USDT_RETURN") == "1"
	combinedJetton := combinedReturn || os.Getenv("DEXWALLET_TEST_COMBINED_TON_USDT_PAYMENT") == "1"
	combinedOffer := os.Getenv("DEXWALLET_TEST_COMBINED_TON_USDT_OFFER") == "1"
	combinedLive := os.Getenv("DEXWALLET_TEST_COMBINED_TON_PAYMENT") == "1"
	payLive := combinedLive || os.Getenv("DEXWALLET_TEST_TON_MERCHANT_PAYMENT") == "1"
	jettonReturn := combinedReturn || os.Getenv("DEXWALLET_TEST_TON_MERCHANT_USDT_RETURN") == "1"
	jettonPay := combinedJetton || os.Getenv("DEXWALLET_TEST_TON_MERCHANT_USDT_PAYMENT") == "1" || jettonReturn
	if independent && (independentUSDT && independentTON || payLive || jettonPay || combinedOffer) {
		t.Fatal("run one independent TON refund test at a time")
	}
	jettonPay = jettonPay || independentUSDT
	payLive = payLive || independentTON
	tokenPrice, tonPrice := "625", "1250"
	if combinedJetton || combinedOffer || independentUSDT {
		tokenPrice, tonPrice = "610", "625"
	}
	if jettonReturn {
		tokenPrice = "6.25"
	}
	rpc := url
	if payLive || jettonPay {
		rpc = "https://testnet.toncenter.com"
		if alt := os.Getenv("DEXWALLET_TEST_TON_CENTER"); alt != "" {
			rpc = alt
		}
	}
	now := time.Now().Unix()
	cfg := chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: rpc, TestUSDTContract: chainassets.TONDepositTestMaster}}, DepositQuotes: &chainassets.DepositQuoteConfig{
		TONCombinedUSDTExecution: combinedJetton || combinedOffer || independentUSDT, TONMerchantUSDTExecution: jettonPay || combinedOffer, TONTestUSDTExecution: jettonPay || combinedOffer, TONNativeExecution: payLive, Version: "ton-fee-test", AsOf: now - 1, ValidUntil: now + 600, TONNative: &chainassets.TONDepositFeeConfig{PlatformWallet: platform, TonAPIURL: url},
		TONTestUSDT: &chainassets.TONDepositFeeConfig{PlatformWallet: platform, TonAPIURL: url},
		Assets:      []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: tonPrice, EstimatedGas: "0.001"}, {AssetID: chainassets.TONDepositTestUSDT, USDPerCoin: tokenPrice, EstimatedGas: "0.001"}}}}
	chain, err := chainassets.New(cfg, solTestLimit{})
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
	tokenLive := os.Getenv("DEXWALLET_TEST_TON_MERCHANT_USDT_PREVIEW") == "1"
	usdtOffer := func() types.MerchantTonUsdtPreviewData {
		t.Helper()
		_, raw := call("POST", prefix+"preview-ton-usdt", ticket, map[string]any{"shareToken": share, "walletAddress": wallet, "includeFeeOffer": true}, 200, "OK")
		var q types.MerchantTonUsdtPreviewData
		if err := json.Unmarshal(raw, &q); err != nil || q.OrderIdx != order || q.Master != chainassets.TONDepositTestMaster {
			t.Fatal(q, err)
		}
		dec := decimal.RequireFromString
		failure := dec(q.GasBudgetTon).Sub(dec(q.WalletPaidTon)).Mul(dec(q.UsdPerTon)).Truncate(2)
		change := dec(q.ChangeNetworkTon).Add(dec(q.ChangeReserveTon)).Mul(dec(q.UsdPerTon)).Truncate(2)
		if q.ChangeBudgetUsd != change.StringFixed(2) || q.FailureBudgetUsd != failure.StringFixed(2) {
			t.Fatal("caps do not match the quoted components", q)
		}
		return q
	}
	if tokenLive {
		q := usdtOffer()
		if !q.InsufficientUsd || q.QuoteIdx != "" {
			t.Fatal("expected estimate only for unfunded test USDT payer", q)
		}
	}
	fund(9700001, "2.00")
	var serial int
	makeOffer := func(asset, failure, change string) types.MerchantTonReserveRequest {
		t.Helper()
		serial++
		idx := fmt.Sprintf("%032x", serial)
		q := chainassets.MerchantTONPreview{OrderIdx: order, WalletAddress: wallet, AmountUSD: "12.50", FailureBudgetUSD: failure, ChangeBudgetUSD: change, ExpiresAt: time.Now().Add(time.Minute).UnixMilli()}
		var terms any = q
		if asset == chainassets.TONDepositTestUSDT {
			terms = backoffice.TONUSDTFeeOffer{MerchantTONUSDTPreview: chainassets.MerchantTONUSDTPreview{OrderIdx: order, WalletAddress: wallet, AmountUSD: q.AmountUSD, ExpiresAt: q.ExpiresAt}, AssetID: asset, FailureBudgetUSD: failure, ChangeBudgetUSD: change}
		}
		snapshot, err := json.Marshal(terms)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.DB.Exec("INSERT INTO merchant_ton_fee_quote(quote_idx,order_id,payer_id,snapshot_json,expires_at) VALUES(?,?,?,?,?)", idx, orderID, actor.UserID, string(snapshot), time.UnixMilli(q.ExpiresAt)); err != nil {
			t.Fatal(err)
		}
		return types.MerchantTonReserveRequest{AssetId: asset, ShareToken: share, QuoteIdx: idx, FailureBudgetUsd: failure, ChangeBudgetUsd: change}
	}
	req := makeOffer("", "1.53", "0.69")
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
	second := makeOffer("", "0.00", "0.00")
	call("POST", prefix+"reserve-ton-fees", ticket, second, 409, "CONFLICT")
	tokenCancel := makeOffer(chainassets.TONDepositTestUSDT, "0.30", "0.15")
	call("POST", prefix+"reserve-ton-fees", ticket, tokenCancel, 409, "CONFLICT")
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
	// A deployment can enable only test USDT. Its grant must not depend on the native route.
	tokenRoutes := *cfg.DepositQuotes
	tokenRoutes.TONNative, tokenRoutes.TONNativeExecution = nil, false
	tokenConfig := cfg
	tokenConfig.DepositQuotes = &tokenRoutes
	tokenOnly, err := chainassets.New(tokenConfig, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	defer tokenOnly.Close()
	s.ChainAssets = tokenOnly
	call("POST", prefix+"reserve-ton-fees", ticket, tokenCancel, 200, "OK")
	for range 2 {
		call("POST", prefix+"release-ton-fees", ticket, types.MerchantTonReleaseRequest{ShareToken: share, QuoteIdx: tokenCancel.QuoteIdx}, 200, "OK")
	}
	if a, h := balances(); !h.IsZero() || !a.Equal(decimal.NewFromInt(10)) {
		t.Fatal("test USDT cancellation did not restore both holds", a, h)
	}
	var due types.MerchantTonReserveRequest
	if tokenLive {
		q := usdtOffer()
		if q.QuoteIdx == "" || q.InsufficientUsd {
			t.Fatal("missing funded test USDT offer", q)
		}
		due = types.MerchantTonReserveRequest{AssetId: chainassets.TONDepositTestUSDT, QuoteIdx: q.QuoteIdx, ShareToken: share, FailureBudgetUsd: q.FailureBudgetUsd, ChangeBudgetUsd: q.ChangeBudgetUsd}
		var data []byte
		if err := s.DB.QueryRow("SELECT snapshot_json FROM merchant_ton_fee_quote WHERE quote_idx=?", q.QuoteIdx).Scan(&data); err != nil {
			t.Fatal(err)
		}
		var stored backoffice.TONUSDTFeeOffer
		if err := json.Unmarshal(data, &stored); err != nil || stored.AssetID != due.AssetId || stored.OrderIdx != order || stored.WalletAddress != wallet || stored.PlatformWallet != platform || len(stored.EmulatedMessageHash) != 64 || stored.ChangeReserveTON != q.ChangeReserveTon {
			t.Fatal("test USDT grant lost the original transfer terms", stored, err)
		}
		t.Logf("test USDT fee caps: %s USD failure, %s USD change (network %s TON + wallet funding %s TON at %s USD/TON)", q.FailureBudgetUsd, q.ChangeBudgetUsd, q.ChangeNetworkTon, q.ChangeReserveTon, q.UsdPerTon)
	} else {
		due = makeOffer(chainassets.TONDepositTestUSDT, "4.43", "3.73")
	}
	wrongAsset := due
	wrongAsset.AssetId = ""
	call("POST", prefix+"reserve-ton-fees", ticket, wrongAsset, 409, "CONFLICT")
	wrongCap := due
	wrongCap.ChangeBudgetUsd = "0.01"
	call("POST", prefix+"reserve-ton-fees", ticket, wrongCap, 409, "CONFLICT")
	for range 2 {
		call("POST", prefix+"reserve-ton-fees", ticket, due, 200, "OK")
	}
	a, h = balances()
	want := decimal.RequireFromString(due.FailureBudgetUsd).Add(decimal.RequireFromString(due.ChangeBudgetUsd))
	if !h.Equal(want) || !a.Add(h).Equal(decimal.NewFromInt(10)) {
		t.Fatal("incorrect test USDT holds", a, h, want)
	}
	call("POST", prefix+"authorize-ton", ticket, types.MerchantTonAuthorizeRequest{ShareToken: share, QuoteIdx: due.QuoteIdx, UserSignature: strings.Repeat("0", 128), OrderSignature: strings.Repeat("0", 128)}, 409, "CONFLICT")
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
	s.ChainAssets = chain
	if payLive || jettonPay {
		if payLive && jettonPay || combinedJetton && jettonReturn && !combinedReturn || combinedOffer {
			t.Fatal("select one TON test channel")
		}
		mode := tonMerchantTestMode{emulator: url, jetton: jettonPay, jettonReturn: jettonReturn, combined: combinedLive || combinedJetton || independent, independent: independent}
		checkLiveTONMerchantPayment(t, s, chain, ticket, wallet, platform, orderID, mode, call)
	} else {
		if combinedOffer {
			checkCombinedJettonReservation(t, s, orderID, ticket, other, call)
			if a, h := balances(); a.String() != "10" || !h.IsZero() {
				t.Fatal("USDT release did not restore all holds", a, h)
			}
		}
		checkUnsentMerchantTON(t, s, actor.UserID, orderID, ticket, other, call, false)
		cfg.DepositQuotes.TONNativeExecution = true
		cfg.DepositQuotes.TONCombinedUSDTExecution, cfg.DepositQuotes.TONMerchantUSDTExecution, cfg.DepositQuotes.TONTestUSDTExecution = true, true, true
		payments, err := chainassets.New(cfg, solTestLimit{})
		if err != nil {
			t.Fatal(err)
		}
		defer payments.Close()
		s.ChainAssets = payments
		checkUnsentMerchantTON(t, s, actor.UserID, orderID, ticket, other, call, true)
		checkCombinedJettonRefund(t, s, actor.UserID, orderID, ticket, other, call)
	}
}

type tonMerchantTestMode struct {
	jetton, jettonReturn, combined, independent bool
	emulator                                    string
}

// The operator must explicitly opt into spending a bounded amount of dedicated test TON.
func checkLiveTONMerchantPayment(t *testing.T, s *shared.ServiceContext, chain *chainassets.Service, ticket, walletAddress, platform string, sourceID int64, mode tonMerchantTestMode, call orderHTTPCall) {
	t.Helper()
	jetton, jettonReturn, combined := mode.jetton, mode.jettonReturn, mode.combined
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	b, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_TON_MERCHANT_KEYS"))
	if err != nil {
		t.Fatal(err)
	}
	var keys struct{ UserMnemonic, PlatformMnemonic []string }
	if err = json.Unmarshal(b, &keys); err != nil {
		t.Fatal(err)
	}
	clear(b)
	payer, err := wallet.SeedToPrivateKey(keys.UserMnemonic, "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(payer)
	sponsor, err := wallet.SeedToPrivateKey(keys.PlatformMnemonic, "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(sponsor)
	const share = "a41e44092c314bebaa19cceb0400931e"
	amount, shortfall, principal, limit := "12.50", "9.50", "0.015574", int64(30000)
	if combined && jettonReturn {
		// Make a few nanoton visible at six decimals while bounding the test spend.
		amount, shortfall, principal, limit = "3.10", "0.10", "0.016", 380000
	}
	res, err := s.DB.Exec(`INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) SELECT merchant_id,'ton-live',merchant_name,title,?,15,methods,?,pay_url,'open',UTC_TIMESTAMP()+INTERVAL 15 MINUTE FROM merchant_order WHERE id=?`, amount, share, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	oid, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "/v1/user/merchant-checkout/"
	var terms struct {
		QuoteIdx, FailureBudgetUsd, ChangeBudgetUsd, OrderIdx, AmountUsd, BalanceUsd, ChainUsd, PrincipalTon, PrincipalUsdt string
	}
	path := "preview-ton"
	assetID := ""
	if jetton {
		path, assetID = "preview-ton-usdt", chainassets.TONDepositTestUSDT
	}
	var input any = types.MerchantTonPreviewRequest{ShareToken: share, WalletAddress: walletAddress, IncludeFeeOffer: true}
	if combined {
		if _, err = s.DB.Exec("UPDATE merchant_order SET methods='balance,combined' WHERE id=?", oid); err != nil {
			t.Fatal(err)
		}
		path = "offer-combined-ton"
		if jetton {
			path = "offer-combined-ton-usdt"
		}
		input = types.MerchantCombinedTonPreviewRequest{ShareToken: share, WalletAddress: walletAddress, BalanceUsd: "3.00"}
	}
	_, raw := call("POST", prefix+path, ticket, input, 200, "OK")
	if err = json.Unmarshal(raw, &terms); err != nil || terms.QuoteIdx == "" {
		t.Fatal("missing live merchant fee offer", err)
	}
	var data string
	if err = s.DB.QueryRow("SELECT snapshot_json FROM merchant_ton_fee_quote WHERE quote_idx=?", terms.QuoteIdx).Scan(&data); err != nil {
		t.Fatal(err)
	}
	var stored struct{ Execution *chainassets.DepositPreview }
	if err = json.Unmarshal([]byte(data), &stored); err != nil || stored.Execution == nil {
		t.Fatal("missing live merchant execution terms", err)
	}
	q := stored.Execution
	expectedAsset := chainassets.TONTestnetNative
	if jetton {
		expectedAsset = chainassets.TONDepositTestUSDT
	}
	if q.FeePayer != platform || q.WalletAddress != walletAddress || q.MerchantOrderIdx != terms.OrderIdx || q.AssetID != expectedAsset {
		t.Fatal("live merchant transfer outside expected scope")
	}
	r, err := q.TONRelay(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	digest := q.TONOrderDigest()
	if combined {
		if terms.AmountUsd != amount || terms.BalanceUsd != "3.00" || terms.ChainUsd != shortfall || (!jetton && (terms.PrincipalTon != "0.0076" || r.Atoms.Int64() > 9600000)) || (jetton && (terms.PrincipalUsdt != principal || r.Atoms.Int64() > limit)) || q.TargetUSD != terms.ChainUsd || q.CombinedBalanceUSD != terms.BalanceUsd {
			t.Fatal("unexpected combined spend", terms)
		}
		t.Logf("combined TON signing fixture quote=%s user_digest=%x order_digest=%x", raw, r.UserDigest, digest)
	}
	if jetton {
		t.Logf("USDT signing fixture quote=%s user_digest=%x order_digest=%x", raw, r.UserDigest, digest)
	}
	reservation := types.MerchantTonReserveRequest{AssetId: assetID, ShareToken: share, QuoteIdx: terms.QuoteIdx, BalanceUsd: terms.BalanceUsd, FailureBudgetUsd: terms.FailureBudgetUsd, ChangeBudgetUsd: terms.ChangeBudgetUsd}
	if mode.independent {
		call("POST", prefix+"reserve-ton-fees", ticket, reservation, 200, "OK")
		call("POST", prefix+"release-ton-fees", ticket, reservation, 200, "OK")
		checkLiveIndependentTON(t, ctx, s, chain, ticket, share, mode.emulator, *q, payer, sponsor, call)
		return
	}
	req := types.MerchantTonAuthorizeRequest{AssetId: assetID, ShareToken: share, QuoteIdx: terms.QuoteIdx, UserSignature: hex.EncodeToString(ed25519.Sign(payer, r.UserDigest)), OrderSignature: hex.EncodeToString(ed25519.Sign(payer, digest[:]))}
	call("POST", prefix+"authorize-ton", ticket, req, 409, "CONFLICT")
	call("POST", prefix+"reserve-ton-fees", ticket, reservation, 200, "OK")
	if combined {
		call("POST", prefix+"reserve-ton-fees", ticket, reservation, 200, "OK")
		preparePath := "prepare-combined-ton-signing"
		if jetton {
			preparePath = "prepare-combined-ton-usdt-signing"
		}
		_, prepared := call("POST", prefix+preparePath, ticket, reservation, 200, "OK")
		if string(prepared) != string(raw) {
			t.Fatal("changed TON split after reservation", string(prepared))
		}
		call("POST", prefix+"pay-balance", ticket, types.PayMerchantBalanceRequest{ShareToken: share, OrderIdx: terms.OrderIdx, AmountUsd: terms.AmountUsd}, 409, "CONFLICT")
	}
	bad := req
	bad.OrderSignature = req.UserSignature
	call("POST", prefix+"authorize-ton", ticket, bad, 400, "INVALID_ARGUMENT")
	call("POST", prefix+"authorize-ton", ticket, req, 200, "OK")
	call("POST", prefix+"authorize-ton", ticket, req, 200, "OK")
	call("POST", prefix+"release-ton-fees", ticket, types.MerchantTonReleaseRequest{ShareToken: share, QuoteIdx: req.QuoteIdx}, 409, "CONFLICT")
	call("POST", prefix+"pay-balance", ticket, types.PayMerchantBalanceRequest{ShareToken: share, OrderIdx: terms.OrderIdx, AmountUsd: terms.AmountUsd}, 409, "CONFLICT")
	bgt := deposit.TonBudget{Sender: walletAddress, Recipient: platform, MaxGrossNano: 12000000, MaxFeeNano: 2000000}
	if jetton {
		bgt.MaxGrossNano, bgt.MaxJettonAtoms, bgt.MaxFeeNano = 0, 30000, 4000000
		if jettonReturn {
			bgt.MaxJettonAtoms = 2800000
			if combined {
				bgt.MaxJettonAtoms = limit
			}
		}
	}
	var before decimal.Decimal
	if err = s.DB.QueryRow("SELECT COALESCE(SUM(balance_usd),0) FROM merchant_payable WHERE merchant_id=(SELECT merchant_id FROM merchant_order WHERE id=?)", oid).Scan(&before); err != nil {
		t.Fatal(err)
	}
	exec := deposit.NewTonExecution(sqlx.NewSqlConnFromDB(s.DB), s.Tx, s.Accounts, chain)
	for ctx.Err() == nil {
		o, e := exec.Step(ctx, terms.QuoteIdx, bgt, sponsor)
		if e != nil {
			t.Log("reconcile", e)
		}
		if o != nil && o.DispatchHash.Valid {
			t.Logf("original quote=%s dispatch=%s state=%s", terms.QuoteIdx, o.DispatchHash.String, o.State)
		}
		if o != nil && (o.State == deposit.TonReview || o.State == deposit.TonFailed) {
			t.Fatal("TON payment requires review", e)
		}
		if o != nil && o.State == deposit.TonCredited {
			repeat, e := exec.Step(ctx, terms.QuoteIdx, bgt, nil)
			if e != nil || repeat.CreditVoucherId != o.CreditVoucherId {
				t.Fatal("recovery", e)
			}
			var after decimal.Decimal
			if jetton {
				var due, netFee decimal.Decimal
				if err = s.DB.QueryRow("SELECT m.balance_usd,q.change_due_usdt,o.paid_fee_usd FROM merchant_payable m JOIN merchant_order o USING(merchant_id) JOIN merchant_ton_fee_quote q ON q.quote_idx=o.ton_quote_idx WHERE o.id=? AND o.state='paid' AND q.change_due_nano IS NULL", oid).Scan(&after, &due, &netFee); err != nil || !after.Sub(before).Equal(decimal.RequireFromString(amount)) {
					t.Fatal("USDT merchant settlement", err, before, after)
				}
				charged, change, err := q.MerchantJettonSettlement(r.Atoms.String(), o.ActualFeeNano.Int64, o.PlatformStorageNano.Int64, o.JettonSenderFeeNano.Int64)
				if err != nil || !due.Equal(change) || !charged.Equal(netFee) || !o.JettonSenderFeeNano.Valid || !o.JettonReserveNano.Valid || !o.JettonExcessNano.Valid {
					t.Fatal("incorrect USDT change or fee sources", due, netFee, err)
				}
				_, raw = call("POST", "/v1/user/merchant-checkout", ticket, map[string]string{"code": share}, 200, "OK")
				var receipt types.MerchantCheckoutData
				if err = json.Unmarshal(raw, &receipt); err != nil || receipt.State != "paid" || receipt.PaymentIdx == "" || receipt.TonChangeDueUsdt != due.StringFixed(6) || receipt.TonChangeDueNano != "" || combined && (receipt.PaidMethod != "combined" || receipt.CombinedTonBalanceUsd != terms.BalanceUsd) {
					t.Fatal("merchant checkout USDT receipt", receipt, err)
				}
				t.Logf("USDT merchant credited: quote=%s dispatch=%s receipt=%s sent=%s USDT total_fee=%d platform_storage=%d wallet_paid=%d platform_reserve=%d fee_usd=%s change_usdt=%s merchant=%s USD", q.QuoteIdx, o.DispatchHash.String, o.ReceiveHash.String, q.PayQuantity, o.ActualFeeNano.Int64, o.PlatformStorageNano.Int64, o.JettonSenderFeeNano.Int64, o.JettonReserveNano.Int64, charged, due, after.Sub(before))
				if jettonReturn && !due.IsPositive() {
					t.Fatal("test payment produced no positive USDT change")
				}
				if due.IsPositive() {
					units := due.Shift(6).IntPart()
					bgt.MaxJettonAtoms = units
					verifyLiveMerchantReturn(t, ctx, s, exec, chain, q.QuoteIdx, chainassets.TONDepositFeeConfig{PlatformWallet: platform, TonAPIURL: mode.emulator}, bgt, sponsor, units)
					_, raw = call("POST", "/v1/user/merchant-checkout", ticket, map[string]string{"code": share}, 200, "OK")
					var final types.MerchantCheckoutData
					if err = json.Unmarshal(raw, &final); err != nil || final.TonChangeDueUsdt != due.StringFixed(6) || final.TonChangeReceiveHash == "" || final.TonChangeFundingNano == "" || final.TonChangeNetworkNano == "" || final.TonChangeNetNano != "" {
						t.Fatal("USDT return checkout", err, final)
					}
				}
				if combined {
					var exact bool
					if err = s.DB.QueryRow(`SELECT a.balance+COALESCE(c.charged_usd,0)=7 AND a.held_balance=0 FROM user_account a JOIN merchant_ton_fee_quote q ON q.payer_id=a.user_id LEFT JOIN merchant_ton_change c ON c.quote_idx=q.quote_idx WHERE q.quote_idx=? AND a.kind='usd_balance'`, q.QuoteIdx).Scan(&exact); err != nil || !exact {
						t.Fatal("incorrect combined USDT payer settlement", err)
					}
				}
				return
			}
			var due int64
			if err = s.DB.QueryRow("SELECT m.balance_usd,q.change_due_nano FROM merchant_payable m JOIN merchant_order o USING(merchant_id) JOIN merchant_ton_fee_quote q ON q.quote_idx=o.ton_quote_idx WHERE o.id=? AND o.state='paid'", oid).Scan(&after, &due); err != nil || !after.Sub(before).Equal(decimal.RequireFromString(amount)) {
				t.Fatal("merchant settlement", err, after, before)
			}
			t.Logf("TON merchant credited: quote=%s dispatch=%s receive=%s principal=%s gas_budget=%s actual_nano=%d platform_storage=%d change_due=%d", q.QuoteIdx, o.DispatchHash.String, o.ReceiveHash.String, terms.PrincipalTon, q.MaxGas, o.ActualFeeNano.Int64, o.PlatformStorageNano.Int64, due)
			if due > 0 {
				verifyLiveMerchantReturn(t, ctx, s, exec, chain, q.QuoteIdx, chainassets.TONDepositFeeConfig{PlatformWallet: platform, TonAPIURL: mode.emulator}, bgt, sponsor, due)
			}
			_, raw = call("POST", "/v1/user/merchant-checkout", ticket, map[string]string{"code": share}, 200, "OK")
			var receipt types.MerchantCheckoutData
			method := "chain"
			if combined {
				method = "combined"
				var balance, held, charged decimal.Decimal
				if err = s.DB.QueryRow(`SELECT a.balance,a.held_balance,COALESCE(c.charged_usd,0) FROM merchant_ton_fee_quote t JOIN user_account a ON t.payer_id=a.user_id AND a.kind='usd_balance' LEFT JOIN merchant_ton_change c USING(quote_idx) WHERE t.quote_idx=?`, terms.QuoteIdx).Scan(&balance, &held, &charged); err != nil || !held.IsZero() || !balance.Add(charged).Equal(decimal.NewFromInt(7)) {
					t.Fatal("incorrect TON split charge", balance, held, charged, err)
				}
				t.Logf("TON split after return available=%s held=%s return fee=%s", balance, held, charged)
			}
			if err = json.Unmarshal(raw, &receipt); err != nil || receipt.PaidMethod != method || receipt.CombinedTonBalanceUsd != terms.BalanceUsd || receipt.State != "paid" || receipt.TonPaymentState != deposit.TonCredited || receipt.PaymentIdx == "" || (due > 0 && receipt.TonChangeReceiveHash == "") {
				t.Fatal("original merchant receipt", receipt, err)
			}
			return
		}
		time.Sleep(3 * time.Second)
	}
	t.Fatal(ctx.Err())
}

func awaitLiveMerchantReturn(t *testing.T, ctx context.Context, exec *deposit.TonExecution, node *chainassets.Service, idx string, route chainassets.TONDepositFeeConfig, b deposit.TonBudget, key ed25519.PrivateKey, due int64) *bm.MerchantTonChange {
	t.Helper()
	for ctx.Err() == nil {
		c, err := exec.StepMerchantReturn(ctx, node, idx, route, b, key)
		if err != nil {
			t.Log("return reconcile", err)
		}
		if c != nil && c.ReceiveHash.Valid {
			again, err := exec.StepMerchantReturn(ctx, node, idx, route, b, nil)
			if err != nil || again.ReceiveHash != c.ReceiveHash || !c.ChargedUsd.Valid {
				t.Fatal("return recovery", c.ReceiveHash, err)
			}
			if c.SentJettonAtoms.Valid {
				if c.SentJettonAtoms.Int64 != due || c.RecipientGainNano.Valid || !c.FundingNano.Valid || !c.FeeNano.Valid {
					t.Fatal("USDT change facts", c.ReceiveHash.String)
				}
			} else if !c.RecipientGainNano.Valid || c.RecipientGainNano.Int64 < due {
				t.Fatal("incomplete native change")
			}
			return c
		}
		time.Sleep(3 * time.Second)
	}
	t.Fatal(ctx.Err())
	return nil
}

func verifyLiveMerchantReturn(t *testing.T, ctx context.Context, s *shared.ServiceContext, exec *deposit.TonExecution, node *chainassets.Service, idx string, route chainassets.TONDepositFeeConfig, b deposit.TonBudget, key ed25519.PrivateKey, due int64) {
	t.Helper()
	c := awaitLiveMerchantReturn(t, ctx, exec, node, idx, route, b, key, due)
	if c.SentJettonAtoms.Valid {
		var original string
		if err := s.DB.QueryRow("SELECT snapshot_json FROM deposit_quote_confirmation WHERE quote_idx=?", idx).Scan(&original); err != nil {
			t.Fatal(err)
		}
		var q chainassets.DepositPreview
		if err := json.Unmarshal([]byte(original), &q); err != nil {
			t.Fatal(err)
		}
		used := decimal.New(c.UsedFailureNano+c.FeeNano.Int64+c.FundingNano.Int64, -9)
		want := decimal.Min(used, decimal.RequireFromString(q.TONChangeBudget)).Mul(decimal.RequireFromString(q.GasUSDPerCoin)).Truncate(2)
		if !c.ChargedUsd.Decimal.Equal(want) {
			t.Fatal("return fee", c.ChargedUsd.Decimal, want)
		}
		t.Logf("USDT merchant return: atoms=%d fee_nano=%d funding_nano=%d charged_usd=%s dispatch=%s receive=%s", due, c.FeeNano.Int64, c.FundingNano.Int64, c.ChargedUsd.Decimal, c.BodyHash, c.ReceiveHash.String)
	} else {
		t.Logf("TON merchant return: due=%d sent=%d net=%d fee=%d charged=%s dispatch=%s receive=%s", due, c.SentNano, c.RecipientGainNano.Int64, c.FeeNano.Int64, c.ChargedUsd.Decimal.StringFixed(2), c.BodyHash, c.ReceiveHash.String)
	}
	var held decimal.Decimal
	if err := s.DB.QueryRow("SELECT a.held_balance FROM user_account a JOIN merchant_ton_fee_quote q ON q.payer_id=a.user_id WHERE q.quote_idx=? AND a.kind='usd_balance'", idx).Scan(&held); err != nil || !held.IsZero() {
		t.Fatal("TON holds after final return", held, err)
	}
}

// Exercise actual emulation and the isolated USD ledger without signing or broadcasting.
func checkCombinedJettonReservation(t *testing.T, s *shared.ServiceContext, sourceID int64, payer, other string, call orderHTTPCall) {
	t.Helper()
	const prefix = "/v1/user/merchant-checkout/"
	const token = "7d92a34a1d774be69774c62c7ff410fa"
	if _, err := s.DB.Exec(`INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) SELECT merchant_id,'ton-jetton-split',merchant_name,title,12.51,15,'balance,combined',?,pay_url,'open',UTC_TIMESTAMP()+INTERVAL 15 MINUTE FROM merchant_order WHERE id=?`, token, sourceID); err != nil {
		t.Fatal(err)
	}
	checkout := func() types.MerchantCheckoutData {
		_, raw := call("POST", "/v1/user/merchant-checkout", payer, map[string]string{"code": token}, 200, "OK")
		var row types.MerchantCheckoutData
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		return row
	}
	offer := func(balance string) (types.MerchantCombinedTonUsdtPreviewData, []byte) {
		_, raw := call("POST", prefix+"offer-combined-ton-usdt", payer, types.MerchantCombinedTonPreviewRequest{ShareToken: token, WalletAddress: tonPreviewWallet, BalanceUsd: balance}, 200, "OK")
		var q types.MerchantCombinedTonUsdtPreviewData
		if err := json.Unmarshal(raw, &q); err != nil {
			t.Fatal(err)
		}
		return q, raw
	}
	q, raw := offer("3.00")
	if q.BalanceUsd != "3.00" || q.ChainUsd != "9.51" || q.PrincipalUsdt != "0.015591" || q.QuoteIdx == "" || q.TonJettonWalletCode == "" || q.InsufficientUsd {
		t.Fatal("missing Jetton offer")
	}
	var data string
	if err := s.DB.QueryRow("SELECT snapshot_json FROM merchant_ton_fee_quote WHERE quote_idx=?", q.QuoteIdx).Scan(&data); err != nil {
		t.Fatal(err)
	}
	var stored struct{ Execution *chainassets.DepositPreview }
	if err := json.Unmarshal([]byte(data), &stored); err != nil || stored.Execution == nil {
		t.Fatal("missing Jetton execution terms", err)
	}
	v := stored.Execution
	relay, err := v.TONRelay(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	digest := v.TONOrderDigest()
	t.Logf("combined USDT signing fixture quote=%s user_digest=%x order_digest=%x", raw, relay.UserDigest, digest)
	v.CombinedBalanceUSD = ""
	if v.TONOrderDigest() == digest {
		t.Fatal("single asset signature reused for split")
	}
	req := types.MerchantTonReserveRequest{AssetId: chainassets.TONDepositTestUSDT, ShareToken: token, QuoteIdx: q.QuoteIdx, BalanceUsd: q.BalanceUsd, FailureBudgetUsd: q.FailureBudgetUsd, ChangeBudgetUsd: q.ChangeBudgetUsd}
	wrong := req
	wrong.AssetId = ""
	call("POST", prefix+"reserve-ton-fees", payer, wrong, 409, "CONFLICT")
	wrong = req
	wrong.BalanceUsd = "0.01"
	call("POST", prefix+"reserve-ton-fees", payer, wrong, 409, "CONFLICT")
	for range 2 {
		call("POST", prefix+"reserve-ton-fees", payer, req, 200, "OK")
	}
	row := checkout()
	if row.State != "processing" || row.CombinedTonUsdtReservedQuoteIdx != q.QuoteIdx || row.CombinedTonReservedQuoteIdx != "" || row.CombinedTonBalanceUsd != q.BalanceUsd {
		t.Fatal("wrong USDT reservation", row)
	}
	var held decimal.Decimal
	if err = s.DB.QueryRow("SELECT a.held_balance FROM user_account a JOIN merchant_ton_fee_quote q ON q.payer_id=a.user_id WHERE q.quote_idx=? AND a.kind='usd_balance'", q.QuoteIdx).Scan(&held); err != nil || held.StringFixed(2) != q.RequiredUsd {
		t.Fatal("unexpected combined USDT holds", held, err)
	}
	call("POST", prefix+"prepare-combined-ton-usdt-signing", other, req, 404, "NOT_FOUND")
	call("POST", prefix+"prepare-combined-ton-signing", payer, req, 409, "CONFLICT")
	_, restored := call("POST", prefix+"prepare-combined-ton-usdt-signing", payer, req, 200, "OK")
	if string(raw) != string(restored) {
		t.Fatal("USDT split was repriced after reservation")
	}
	call("POST", prefix+"pay-balance", payer, types.PayMerchantBalanceRequest{ShareToken: token, OrderIdx: q.OrderIdx, AmountUsd: q.AmountUsd}, 409, "CONFLICT")
	for range 2 {
		call("POST", prefix+"release-ton-fees", payer, req, 200, "OK")
	}
	call("POST", prefix+"prepare-combined-ton-usdt-signing", payer, req, 404, "NOT_FOUND")

	if checkout().State != "open" {
		t.Fatal("USDT cancellation did not reopen checkout")
	}
	time.Sleep(10 * time.Second)
	short, _ := offer("10.00")
	if !short.InsufficientUsd || short.QuoteIdx != "" || short.TonAuthorizationHash != "" || short.TonRecipient != "" {
		t.Fatal("insufficient funds returned signable terms")
	}
}
