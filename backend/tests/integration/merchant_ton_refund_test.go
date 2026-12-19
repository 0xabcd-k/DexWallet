//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type tonPaidFixture struct {
	db                                              *sql.DB
	ctx                                             context.Context
	svc, disabled                                   *bo.Service
	q                                               chainassets.DepositPreview
	platformSignature, orderSignature, dispatchHash string
	other, voucher                                  int64
}

func (f tonPaidFixture) payouts(t *testing.T) *bo.TONPayouts {
	t.Helper()
	svc, err := bo.NewTestnetTONPayouts(f.db, strings.Repeat("i", 32))
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// Recreate the credited Testnet payment with its public, expired W5 signatures.
// The combined payment already settled its change fee. Single-asset fixtures leave it pending.
func tonPaidOrder(t *testing.T, name string) tonPaidFixture {
	t.Helper()
	return creditedTONOrder(t, name, chainassets.TONTestnetNative, false)
}

func creditedTONOrder(t *testing.T, name, asset string, enableUSDT bool) tonPaidFixture {
	t.Helper()
	return creditedTONFixture(t, name, asset, enableUSDT, false)
}

func combinedTONOrder(t *testing.T, name string) tonPaidFixture {
	t.Helper()
	return creditedTONFixture(t, name, chainassets.TONTestnetNative, false, true)
}

func combinedTONUSDTOrder(t *testing.T, name string) tonPaidFixture {
	t.Helper()
	return creditedTONFixture(t, name, chainassets.TONDepositTestUSDT, false, true)
}

func creditedTONFixture(t *testing.T, name, asset string, enableUSDT, combined bool) tonPaidFixture {
	t.Helper()
	var f struct {
		Original                                                                              chainassets.DepositPreview
		UserSignature, OrderSignature, PlatformSignature, AuthHash, DispatchHash, ReceiveHash string
	}
	read := func(file string) {
		t.Helper()
		data, err := os.ReadFile("../../logic/chainreceipt/testdata/" + file + ".json")
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(data, &f); err != nil {
			t.Fatal(err)
		}
	}
	var changeNano, changeUSDT, jettonKey, senderPaid, excess, reserve, surplus any
	paidFee, total, storage := "1.5267675", 1221423, 9
	if asset == chainassets.TONDepositTestUSDT {
		if combined {
			read("ton-combined-usdt-dispatch")
			f.ReceiveHash = "0669e6dcb063694c99c801726cef30ade9f7dc7722f6c063236f656b0794fab8"
			paidFee, total, storage = "2.21838125", 3549434, 12
			senderPaid, excess, reserve, surplus = 5, 47785323, 0, 13
			changeUSDT = "0.000003"
		} else {
			read("ton-merchant-usdt-return")
			read("ton-merchant-usdt-dispatch")
			f.ReceiveHash = "092f40e6877fae382d82edbf3494a1ad8ae3caa7e75d0164cad4ae145aa5213b"
			paidFee, total, storage = "4.4374125", 3551256, 923
			senderPaid, excess, reserve, surplus = 402, 47784926, 0, 12
			changeUSDT = "0.000004"
		}
		u, _ := hex.DecodeString(f.UserSignature)
		p, _ := hex.DecodeString(f.PlatformSignature)
		relay, e := f.Original.TONRelay(u, p)
		if e != nil || relay.Jetton == nil {
			t.Fatal(e)
		}
		f.AuthHash, f.DispatchHash = relay.AuthHash, relay.DispatchHash
		jettonKey = chainassets.TONJettonPaymentKey(relay.Sender, relay.Jetton.PaymentHash)
	} else if combined {
		read("ton-combined-signing")
		paidFee, total, storage, changeNano = "1.56082625", 1275917, 27256, 14
	} else {
		read("ton-merchant-payment")
		changeNano = 13
	}
	q := f.Original

	db, users := userDatabase(t, name)
	seedBaseMerchant(t, db)
	client := redis.NewClient(&redis.Options{Addr: testenv.RedisAddress, Password: os.Getenv("DEXWALLET_REDIS_PASSWORD")})
	t.Cleanup(func() { client.Close() })
	ns := testRun.Name("redis", name)
	ctx := merchantRefundContext(t, context.Background(), merchantSolFixture{db: db, ns: ns})
	conn, tx := sqlx.NewSqlConnFromDB(db), transaction.New(db)
	ledger := &ledgerFixture{db, account.New(am.NewUserAccountModel(conn)), tx}
	s, err := newMerchantFixtureService(conn, tx, users, client, ns, ledger.accounts, bo.Config{TONTestnetRefunds: combined, TONTestnetUSDTRefunds: combined, TONTestnetCombinedRefunds: combined && asset == chainassets.TONDepositTestUSDT})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Decode(bo.OrderRealm, q.MerchantOrderIdx)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	other, err := ledger.post(funding(1, 1, "10.00"))
	if err != nil {
		t.Fatal(err)
	}
	var failure, change int64
	var principal sql.NullInt64
	balance := decimal.Zero
	if combined {
		balance = decimal.RequireFromString(q.CombinedBalanceUSD)
	}
	err = tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
		var e error
		failure, e = ledger.accounts.Hold(ctx, session, account.HoldRequest{UserID: 1, BusinessType: account.BusinessTONMerchantFailure, BusinessID: 1, Amount: decimal.RequireFromString(q.TONFailureFeeCapUSD)})
		if e != nil {
			return e
		}
		if _, e = ledger.accounts.Release(ctx, session, failure, am.HoldNotExecuted); e != nil {
			return e
		}
		change, e = ledger.accounts.Hold(ctx, session, account.HoldRequest{UserID: 1, BusinessType: account.BusinessTONMerchantChange, BusinessID: 1, Amount: decimal.RequireFromString(q.TONChangeCapUSD)})
		if e != nil || !combined {
			return e
		}
		fee := decimal.RequireFromString("0.63")
		if asset == chainassets.TONDepositTestUSDT {
			fee = decimal.RequireFromString("1.81")
		}
		if _, e = ledger.accounts.ConsumeWithReturn(ctx, session, change, []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: fee}}, decimal.RequireFromString(q.TONChangeCapUSD).Sub(fee)); e != nil {
			return e
		}
		hold, e := ledger.accounts.Hold(ctx, session, account.HoldRequest{UserID: 1, BusinessType: account.BusinessCombinedTONPrincipal, BusinessID: 1, Amount: balance})
		if e != nil {
			return e
		}
		principal = sql.NullInt64{Int64: hold, Valid: true}
		_, e = ledger.accounts.Consume(ctx, session, hold, []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: balance}})
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	amount := decimal.RequireFromString(q.TargetUSD).Add(balance)
	voucher, err := ledger.post(account.Posting{Source: account.Source{Type: account.BusinessPayment, ID: id, Action: account.ActionPost}, Entries: []account.Entry{
		{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: amount}, {System: account.SystemMerchantPayable, Side: account.SideCredit, Amount: amount}}})
	if err != nil {
		t.Fatal(err)
	}
	at, expires := time.UnixMilli(q.QuotedAt).UTC(), time.UnixMilli(q.ExpiresAt).UTC()
	snap, _ := json.Marshal(q)
	mustExec(t, db, `INSERT INTO merchant_order(id,merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at,ton_quote_idx,paid_fee_usd)
 VALUES(?,1,'book','Shop','Book',?,15,'chain',?,'https://example.test','paid',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE,?,?)`, id, amount, strings.Repeat("b", 32), q.QuoteIdx, paidFee)
	// Merchant has 9.40 from other orders in the combined USDT scenario.
	mustExec(t, db, "INSERT INTO merchant_payable(merchant_id,balance_usd) VALUES(1,12.50)")
	mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)", q.QuoteIdx, snap, expires, at)
	mustExec(t, db, `INSERT INTO merchant_ton_fee_quote(quote_idx,order_id,payer_id,snapshot_json,reserved_at,accepted_at,expires_at,change_due_nano,change_due_usdt,failure_hold_id,change_hold_id,combined_balance_usd,principal_hold_id)
 VALUES(?,?,1,?,?,?,?,?,?,?,?,?,?)`, q.QuoteIdx, id, snap, at, at, expires, changeNano, changeUSDT, failure, change, balance, principal)
	if combined {
		mustExec(t, db, "UPDATE merchant_order SET combined_ton_id=1,methods='combined' WHERE id=?", id)
		mustExec(t, db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
	}
	mustExec(t, db, `INSERT INTO ton_deposit_order(quote_idx,auth_hash,user_signature,order_signature,accepted_at,state,platform_signature,dispatch_hash,receive_hash,actual_fee_nano,platform_storage_nano,credit_voucher_id,credited_usd,failure_fee_cap_usd,failure_fee_hold_id,jetton_payment_key,jetton_sender_fee_nano,jetton_excess_nano,jetton_reserve_nano,relay_surplus_nano)
 VALUES(?,?,?,?,?,'credited',?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, q.QuoteIdx, f.AuthHash, f.UserSignature, f.OrderSignature, at, f.PlatformSignature, f.DispatchHash, f.ReceiveHash, total, storage, voucher, amount, q.TONFailureFeeCapUSD, failure, jettonKey, senderPaid, excess, reserve, surplus)
	enabled, err := newMerchantFixtureService(conn, tx, users, client, ns, ledger.accounts, bo.Config{TONTestnetRefunds: !combined, TONTestnetUSDTRefunds: enableUSDT, TONTestnetCombinedRefunds: combined && asset == chainassets.TONTestnetNative, TONTestnetCombinedUSDTRefunds: combined && asset == chainassets.TONDepositTestUSDT})
	if err != nil {
		t.Fatal(err)
	}
	return tonPaidFixture{db, ctx, enabled, s, q, f.PlatformSignature, f.OrderSignature, f.DispatchHash, other, voucher}
}

func tonRefundPreviewChain(t *testing.T, q chainassets.DepositPreview, endpoint string) *chainassets.Service {
	t.Helper()
	now := time.Now().Unix()
	cfg := chainassets.DepositQuoteConfig{Version: "test-ton-refund", AsOf: now - 1, ValidUntil: now + 180,
		Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: "2", EstimatedGas: "0.001"}}, TONNative: &chainassets.TONDepositFeeConfig{PlatformWallet: q.FeePayer, TonAPIURL: endpoint}}
	chain, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: endpoint}}, DepositQuotes: &cfg}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	return chain
}

func TestMerchantTONRefundSource(t *testing.T) {
	f := tonPaidOrder(t, "merchant_ton_refund")
	db, ctx, q, s := f.db, f.ctx, f.q, f.disabled
	conn := sqlx.NewSqlConnFromDB(db)
	other, voucher := f.other, f.voucher
	order, err := s.FindOrder(ctx, "book")
	if err != nil {
		t.Fatal(err)
	}
	read := func() (deposit.MerchantTONRefundSource, error) {
		return deposit.ReadMerchantTONRefundSource(ctx, conn, order, q.MerchantOrderIdx, chainassets.TONTestnetNative)
	}
	for range 2 {
		v, e := read()
		if e != nil || v.Principal.String() != "0.01" || v.Charged.String() != "0.001221414" || v.Change.String() != "0.000000013" {
			t.Fatal(v, e)
		}
	}
	endpoint := os.Getenv("DEXWALLET_TEST_TON_REFUND_EMULATOR")
	live := endpoint != ""
	if !live {
		endpoint = "http://127.0.0.1:1"
	}
	chain := tonRefundPreviewChain(t, q, endpoint)
	defer chain.Close()
	if _, e := s.PreviewMerchantTONUSDTRefund(ctx, testTONUSDTRefundEstimate{}, "book"); e == nil {
		t.Fatal("USDT refund accepted a native payment")
	}
	if asset, e := s.MerchantTONRefundAsset(ctx, chain, order); e != nil || asset != chainassets.TONTestnetNative {
		t.Fatal("missing native preview", e)
	}
	if live {
		v, e := s.PreviewMerchantTONRefund(ctx, chain, "book")
		if e != nil || v.ExecutionEnabled || v.QuoteIdx != "" || v.PaymentIdx == "" || v.WalletHint != "0:a393…ef7a" || v.PrincipalTON != "0.01" || v.PrincipalValueUSD != "0.02" ||
			v.Estimate.Gain.LessThan(decimal.New(1, -2)) || !v.Estimate.Sent.Equal(v.Estimate.Gain.Add(v.Estimate.RecipientFee)) ||
			!v.Estimate.NetworkFee.IsPositive() || v.Estimate.NetworkFee.GreaterThan(v.Estimate.Cap) || v.Estimate.ExpiresAt <= time.Now().UnixMilli() {
			t.Fatal(v, e)
		}
		t.Logf("TON Testnet refund preview %+v", v)
	}
	var clean bool
	if err = db.QueryRow(`SELECT balance_usd=12.50 AND (SELECT COUNT(*) FROM account_hold)=2 AND (SELECT COUNT(*) FROM merchant_ton_change)=0 FROM merchant_payable WHERE merchant_id=1`).Scan(&clean); err != nil || !clean {
		t.Fatal("preview changed merchant funds or payment change", err)
	}
	order.CombinedTonId.Valid = true
	if asset, e := s.MerchantTONRefundAsset(ctx, chain, order); e != nil || asset != "" {
		t.Fatal("single payment exposed as combined", e)
	}
	if _, e := read(); e == nil {
		t.Fatal("single payment accepted as combined")
	}
	order.CombinedTonId.Valid = false
	for _, tc := range []struct {
		query     string
		bad, good any
	}{
		{"UPDATE merchant_ton_fee_quote SET change_due_nano=?", 0, 13},
		{"UPDATE ton_deposit_order SET actual_fee_nano=?", 1221424, 1221423},
		{"UPDATE ton_deposit_order SET credit_voucher_id=?", other, voucher},
		{"UPDATE ton_deposit_order SET platform_signature=?", strings.Repeat("0", 128), f.platformSignature},
		{"UPDATE ton_deposit_order SET order_signature=?", strings.Repeat("0", 128), f.orderSignature},
		{"UPDATE ton_deposit_order SET dispatch_hash=?", strings.Repeat("a", 64), f.dispatchHash},
	} {
		mustExec(t, db, tc.query, tc.bad)
		if _, e := read(); e == nil {
			t.Fatal("accepted tampered source", tc.query)
		}
		mustExec(t, db, tc.query, tc.good)
	}
	if _, e := read(); e != nil {
		t.Fatal(e)
	}
}

type testTONUSDTRefundEstimate struct {
	chainassets.TONUSDTRefundEstimate
}

func (testTONUSDTRefundEstimate) SupportsMerchantTONUSDTPreview() bool { return true }
func (e testTONUSDTRefundEstimate) EstimateMerchantTONUSDTRefund(context.Context, int64, chainassets.DepositPreview) (chainassets.TONUSDTRefundEstimate, error) {
	return e.TONUSDTRefundEstimate, nil
}

func tonUSDTRefundPreviewChain(t *testing.T, q chainassets.DepositPreview, endpoint string) *chainassets.Service {
	t.Helper()
	now := time.Now().Unix()
	route := &chainassets.TONDepositFeeConfig{PlatformWallet: q.FeePayer, TonAPIURL: endpoint}
	cfg := chainassets.DepositQuoteConfig{Version: "test-ton-usdt-refund", AsOf: now - 1, ValidUntil: now + 180,
		Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: "1000", EstimatedGas: "0.001"}, {AssetID: chainassets.TONDepositTestUSDT, USDPerCoin: "1.02", EstimatedGas: "0.001"}}, TONNative: route, TONTestUSDT: route}
	chain, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: endpoint, TestUSDTContract: chainassets.TONDepositTestMaster}}, DepositQuotes: &cfg}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	return chain
}

func TestMerchantTONUSDTRefundSource(t *testing.T) {
	f := creditedTONOrder(t, "mer_ton_usdt_refund", chainassets.TONDepositTestUSDT, false)
	db, ctx, q, s := f.db, f.ctx, f.q, f.svc
	order, err := s.FindOrder(ctx, "book")
	if err != nil {
		t.Fatal(err)
	}
	conn := sqlx.NewSqlConnFromDB(db)
	read := func() (deposit.MerchantTONRefundSource, error) {
		return deposit.ReadMerchantTONRefundSource(ctx, conn, order, q.MerchantOrderIdx, chainassets.TONDepositTestUSDT)
	}
	v, err := read()
	if err != nil || v.Principal.String() != "2" || v.Charged.String() != "0.709986" || v.Change.String() != "0.000004" || v.WalletPaidTON.String() != "0.000000402" || v.Recipient != q.WalletAddress || v.Sender != q.FeePayer {
		t.Fatal("original USDT receipt", v.Principal, v.Charged, v.Change, v.WalletPaidTON, err)
	}
	endpoint := os.Getenv("DEXWALLET_TEST_TON_REFUND_EMULATOR")
	live := endpoint != ""
	if !live {
		endpoint = "http://127.0.0.1:1"
	}
	chain := tonUSDTRefundPreviewChain(t, q, endpoint)
	defer chain.Close()
	if got, e := s.MerchantTONRefundAsset(ctx, chain, order); e != nil || got != chainassets.TONDepositTestUSDT {
		t.Fatal(got, e)
	}
	if _, e := s.PreviewMerchantTONRefund(ctx, tonRefundQuote(556872), "book"); e == nil {
		t.Fatal("native refund accepted Jettons")
	}
	// A previously deployed Jetton wallet may still need funding. Combine the
	// two TON costs before rounding, independently of the USDT principal.
	fixture := testTONUSDTRefundEstimate{chainassets.TONUSDTRefundEstimate{
		USDPerTON: decimal.NewFromInt(1000), USDPerUSDT: decimal.New(51, -1),
		NetworkFee: decimal.New(2888710, -9), AccountFunding: decimal.New(105340, -9), ExpiresAt: time.Now().Add(time.Minute).UnixMilli(),
	}}
	for range 2 {
		result, e := s.PreviewMerchantTONUSDTRefund(ctx, fixture, "book")
		if e != nil || result.PrincipalValueUSD != "10.2" || result.EstimatedDebitUSD != "13.19" || result.ShortfallUSD != "0.69" || result.AvailableUSD != "12.50" || result.WalletPaidTON != "0.000000402" {
			t.Fatal("separate rates and shortfall", result, e)
		}
	}
	if live {
		result, e := s.PreviewMerchantTONUSDTRefund(ctx, chain, "book")
		if e != nil || result.PaymentIdx == "" || result.WalletHint != "0:a393…ef7a" || result.PrincipalUSDT != "2" || result.PrincipalValueUSD != "2.04" || result.OriginalFeeUSDT != "0.709986" || result.ChangeUSDT != "0.000004" || result.AvailableUSD != "12.50" || !result.Estimate.NetworkFee.IsPositive() || result.Estimate.AccountFunding.IsNegative() || result.Estimate.ExpiresAt <= time.Now().UnixMilli() {
			t.Fatal(result, e)
		}
		t.Logf("TON Testnet test USDT refund preview %+v", result)
	}
	var clean bool
	if err = db.QueryRow(`SELECT balance_usd=12.50 AND refund_held_usd=0 AND (SELECT COUNT(*) FROM account_hold)=2 AND (SELECT COUNT(*) FROM merchant_ton_refund)=0 AND (SELECT COUNT(*) FROM merchant_ton_change)=0 FROM merchant_payable WHERE merchant_id=1`).Scan(&clean); err != nil || !clean {
		t.Fatal("estimate created a refund or changed funds", err)
	}
	order.CombinedTonId.Valid = true
	if _, err = read(); err == nil {
		t.Fatal("single USDT payment accepted as combined")
	}
	order.CombinedTonId.Valid = false
	var key string
	if err = db.QueryRow("SELECT jetton_payment_key FROM ton_deposit_order").Scan(&key); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		sql       string
		bad, good any
	}{
		{"UPDATE ton_deposit_order SET jetton_payment_key=?", strings.Repeat("0", 64), key},
		{"UPDATE ton_deposit_order SET jetton_sender_fee_nano=?", 10000, 402},
		{"UPDATE merchant_ton_fee_quote SET change_due_usdt=?", "0.000005", "0.000004"},
		{"UPDATE ton_deposit_order SET credit_voucher_id=?", f.other, f.voucher},
		{"UPDATE ton_deposit_order SET order_signature=?", strings.Repeat("0", 128), f.orderSignature},
	} {
		mustExec(t, db, tc.sql, tc.bad)
		if _, err = read(); err == nil {
			t.Fatal("accepted changed USDT receipt", tc.sql)
		}
		mustExec(t, db, tc.sql, tc.good)
	}
	if _, err = read(); err != nil {
		t.Fatal(err)
	}
}
