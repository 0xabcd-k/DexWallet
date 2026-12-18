//go:build integration

package integration

import (
	"context"
	"database/sql"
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
// No signing key is needed. The original change is still due in this fixture.
func tonPaidOrder(t *testing.T, name string) tonPaidFixture {
	t.Helper()
	var f struct {
		Original                                                                              chainassets.DepositPreview
		UserSignature, OrderSignature, PlatformSignature, AuthHash, DispatchHash, ReceiveHash string
	}
	data, err := os.ReadFile("../../logic/chainreceipt/testdata/ton-merchant-payment.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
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
	s, err := newMerchantFixtureService(conn, tx, users, client, ns, ledger.accounts, bo.Config{})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Decode(bo.OrderRealm, q.MerchantOrderIdx)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	other, err := ledger.post(funding(1, 1, "3.00"))
	if err != nil {
		t.Fatal(err)
	}
	var failure, change int64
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
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	amount := decimal.RequireFromString(q.TargetUSD)
	voucher, err := ledger.post(account.Posting{Source: account.Source{Type: account.BusinessPayment, ID: id, Action: account.ActionPost}, Entries: []account.Entry{
		{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: amount}, {System: account.SystemMerchantPayable, Side: account.SideCredit, Amount: amount}}})
	if err != nil {
		t.Fatal(err)
	}
	at, expires := time.UnixMilli(q.QuotedAt).UTC(), time.UnixMilli(q.ExpiresAt).UTC()
	snap, _ := json.Marshal(q)
	mustExec(t, db, `INSERT INTO merchant_order(id,merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at,ton_quote_idx,paid_fee_usd)
 VALUES(?,1,'book','Shop','Book',12.50,15,'chain',?,'https://example.test','paid',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE,?,'1.5267675')`, id, strings.Repeat("b", 32), q.QuoteIdx)
	mustExec(t, db, "INSERT INTO merchant_payable(merchant_id,balance_usd) VALUES(1,12.50)")
	mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)", q.QuoteIdx, snap, expires, at)
	mustExec(t, db, `INSERT INTO merchant_ton_fee_quote(quote_idx,order_id,payer_id,snapshot_json,reserved_at,accepted_at,expires_at,change_due_nano,failure_hold_id,change_hold_id)
 VALUES(?,?,1,?,?,?,?,13,?,?)`, q.QuoteIdx, id, snap, at, at, expires, failure, change)
	mustExec(t, db, `INSERT INTO ton_deposit_order(quote_idx,auth_hash,user_signature,order_signature,accepted_at,state,platform_signature,dispatch_hash,receive_hash,actual_fee_nano,platform_storage_nano,credit_voucher_id,credited_usd,failure_fee_cap_usd,failure_fee_hold_id)
 VALUES(?,?,?,?,?,'credited',?,?,?,1221423,9,?,12.50,1.52,?)`, q.QuoteIdx, f.AuthHash, f.UserSignature, f.OrderSignature, at, f.PlatformSignature, f.DispatchHash, f.ReceiveHash, voucher, failure)
	enabled, err := newMerchantFixtureService(conn, tx, users, client, ns, ledger.accounts, bo.Config{TONTestnetRefunds: true})
	if err != nil {
		t.Fatal(err)
	}
	return tonPaidFixture{db, ctx, enabled, s, q, f.PlatformSignature, f.OrderSignature, f.DispatchHash, other, voucher}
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
		return deposit.ReadMerchantTONRefundSource(ctx, conn, order, q.MerchantOrderIdx)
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
	now := time.Now().Unix()
	cfg := chainassets.DepositQuoteConfig{Version: "test-ton-refund", AsOf: now - 1, ValidUntil: now + 180,
		Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: "2", EstimatedGas: "0.001"}}, TONNative: &chainassets.TONDepositFeeConfig{PlatformWallet: q.FeePayer, TonAPIURL: endpoint}}
	chain, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: endpoint}}, DepositQuotes: &cfg}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	if ok, e := s.MerchantTONRefundAvailable(ctx, chain, order); e != nil || !ok {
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
	if ok, e := s.MerchantTONRefundAvailable(ctx, chain, order); e != nil || ok {
		t.Fatal("combined receipt exposed", e)
	}
	if _, e := read(); e == nil {
		t.Fatal("combined receipt allowed")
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
