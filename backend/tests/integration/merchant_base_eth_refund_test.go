//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type originalBaseOrder struct {
	Quote           chainassets.DepositPreview
	Signature, Wire string
	Evidence        chainassets.BaseEvidence
	tx              types.Transaction
}

func readBaseETHOrder(t *testing.T) *originalBaseOrder {
	t.Helper()
	return readBaseOrder(t, "eth")
}

func readBaseOrder(t *testing.T, coin string) *originalBaseOrder {
	t.Helper()
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/base-merchant-" + coin + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var f originalBaseOrder
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if err = f.tx.UnmarshalBinary(hexutil.MustDecode(f.Wire)); err != nil {
		t.Fatal(err)
	}
	return &f
}

// Read-only. No key, order creation, payout reservation or RPC broadcast.
func TestMerchantBaseETHRefundSepoliaPreview(t *testing.T) {
	rpc := os.Getenv("DEXWALLET_TEST_BASE_MERCHANT_QUOTE_RPC")
	if rpc == "" {
		t.Skip("explicit Base Sepolia quote RPC required")
	}
	f := readBaseETHOrder(t)
	q := f.Quote
	now := time.Now().Unix()
	cfg := chainassets.DepositQuoteConfig{Version: "test-refund", AsOf: now - 10, ValidUntil: now + 300, BaseETHExecutionWindow: time.Minute,
		BaseETH: &chainassets.BaseDepositFeeConfig{FeePayer: q.FeePayer, Recipient: q.FeePayer},
		Assets:  []chainassets.DepositQuoteRate{{AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "2400", EstimatedGas: "0"}}}
	endpoint := func(url string) *chainassets.Service {
		s, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: url}}, DepositQuotes: &cfg}, wdTestLimiter{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	ctx := context.Background()
	if url := os.Getenv("DEXWALLET_TEST_BASE_TRACE_RPC"); url != "" {
		e, err := endpoint(url).ReadBaseDepositETHEvidence(ctx, chainassets.BaseSepolia, f.tx.Hash().Hex())
		if err != nil {
			t.Fatal(err)
		}
		f.Evidence = e
	}
	receipt, err := chainreceipt.VerifyBaseDeposit(f.Evidence, &f.tx, q, f.Signature)
	if err != nil || receipt.Transaction.Slot != 66011471 || receipt.Transaction.FeeAtoms != "5992950122509" {
		t.Fatal("original Base payment", err)
	}
	terms, err := q.MerchantBasePayment()
	if err != nil {
		t.Fatal(err)
	}
	chain := endpoint(rpc)
	_, change, _ := terms.Settle(big.NewInt(5992950122509))
	const changeHash = "0xcce65639186cdc9cf0827e08dac12d1b5e98d406db24cfa730b1049125b343eb"
	returned, err := chainreceipt.NewBaseVerifier(chain).Verify(ctx, chainreceipt.BaseRequest{
		Network: chainassets.BaseSepolia, AssetID: q.AssetID, Hash: changeHash,
		Recipient: q.WalletAddress, Atoms: change.Shift(terms.Decimals).String(),
	})
	if err != nil || returned.Transaction.Slot != 66017225 || !strings.EqualFold(returned.Event.SourceOwner, q.FeePayer) {
		t.Fatal("original Base change", err)
	}
	t.Logf("change=%s returned_wei=%s change_gas_wei=%s", changeHash, returned.Event.Atoms, returned.Transaction.FeeAtoms)
	// A10 returned the principal independently of the A07 change above.
	const refundHash = "0x2260d3b90bb916c04d01c0bccf47871637cce2847295d4d6d7ce917e5cafef99"
	refund, err := chainreceipt.NewBaseVerifier(chain).Verify(ctx, chainreceipt.BaseRequest{
		Network: chainassets.BaseSepolia, AssetID: q.AssetID, Hash: refundHash,
		Recipient: q.WalletAddress, Atoms: terms.Principal.Shift(terms.Decimals).String(),
	})
	if err != nil || refund.Transaction.Slot != 72783157 || !strings.EqualFold(refund.Event.SourceOwner, q.FeePayer) ||
		refund.Transaction.ExecutionFeeAtoms != "147204137550" || refund.Transaction.L1FeeAtoms != "7563930511" ||
		refund.Transaction.OperatorFeeAtoms != "0" || refund.Transaction.FeeAtoms != "154768068061" {
		t.Fatal("original Base refund", refund.Transaction, err)
	}
	t.Logf("refund=%s returned_wei=%s fee_wei=%s", refundHash, refund.Event.Atoms, refund.Transaction.FeeAtoms)
	v, err := chain.EstimateMerchantBaseRefund(ctx, 1, q)
	if err != nil {
		t.Fatal(err)
	}
	if v.ETHRate.String() != "2400" || terms.Principal.String() != "0.000005" || !v.Expires.After(time.Now()) || v.Fee.EstimateETH == "0" {
		t.Fatal(v)
	}
	t.Logf("verified=%s principal_eth=%s block=%s fee_eth=%s cap_eth=%s fee_usd=%s cap_usd=%s", f.tx.Hash().Hex(), terms.Principal, v.BlockHash, v.Fee.EstimateETH, v.Fee.BudgetETH, v.Fee.EstimateUSD, v.Fee.BudgetUSD)
}

func merchantBaseOrderFixture(t *testing.T, name string, f *originalBaseOrder) (*sql.DB, *bo.Service, context.Context, chainassets.DepositPreview, *bo.Service) {
	t.Helper()
	q := f.Quote
	db, users := userDatabase(t, name)
	seedBaseMerchant(t, db)
	client := redis.NewClient(&redis.Options{Addr: testenv.RedisAddress, Password: os.Getenv("DEXWALLET_REDIS_PASSWORD")})
	t.Cleanup(func() { client.Close() })
	ns := testRun.Name("redis", name)
	ctx := merchantRefundContext(t, context.Background(), merchantSolFixture{db: db, ns: ns})
	conn, tx := sqlx.NewSqlConnFromDB(db), transaction.New(db)
	ledger := account.New(am.NewUserAccountModel(conn))
	svc, err := newMerchantFixtureService(conn, tx, users, client, ns, ledger, bo.Config{
		BaseSepoliaUSDCRefunds:         q.AssetID == baseusdc.AssetID && q.CombinedBalanceUSD == "",
		BaseSepoliaCombinedETHRefunds:  q.AssetID == chainassets.BaseSepoliaETH && q.CombinedBalanceUSD != "",
		BaseSepoliaCombinedUSDCRefunds: q.AssetID == baseusdc.AssetID && q.CombinedBalanceUSD != "",
	})
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at,base_quote_idx)
 VALUES(1,'book','Shop','Book',0.01,15,'chain',?,'https://example.test','processing',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE,?)`, strings.Repeat("a", 32), q.QuoteIdx)
	snap, _ := json.Marshal(q)
	at := time.UnixMilli(q.QuotedAt).UTC()
	mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)", q.QuoteIdx, snap, time.UnixMilli(q.ExpiresAt).UTC(), at)
	mustExec(t, db, "INSERT INTO merchant_base_payment(quote_idx,order_id,payer_id,accepted_at,broadcast_started_at) VALUES(?,1,1,?,?)", q.QuoteIdx, at, at)
	if q.CombinedBalanceUSD != "" {
		mustExec(t, db, "INSERT INTO user_account(user_id,kind,balance) VALUES(1,'usd_balance',1)")
		err = tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
			if e := deposit.ReserveMerchantBaseGas(ctx, session, ledger, 1, q); e != nil {
				return e
			}
			hold, e := ledger.Hold(ctx, session, account.HoldRequest{UserID: 1, BusinessID: 1, BusinessType: account.BusinessCombinedBasePrincipal, Amount: decimal.RequireFromString(q.CombinedBalanceUSD)})
			if e != nil {
				return e
			}
			_, e = session.ExecCtx(ctx, `INSERT INTO merchant_combined_base_quote(id,quote_idx,order_id,payer_id,balance_usd,snapshot_json,state,expires_at,reserved_at,principal_hold_id)
 VALUES(1,?,1,1,?,?,'accepted',?,?,?)`, q.QuoteIdx, q.CombinedBalanceUSD, snap, time.UnixMilli(q.ExpiresAt).UTC(), at, hold)
			return e
		})
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, db, "UPDATE merchant_order SET combined_base_id=1, amount_usd=0.02, methods='combined'")
	}
	hash := f.tx.Hash().Hex()
	mustExec(t, db, `INSERT INTO base_deposit_order(asset_id,quote_idx,user_signature,accepted_at,state,sponsor,sponsor_nonce,signed_wire,tx_hash)
 VALUES(?,?,?,?,'signed',?,?,?,?)`, q.AssetID, q.QuoteIdx, f.Signature, at, q.FeePayer, f.tx.Nonce(), f.Wire, hash)
	node := merchantBaseHistory{historicalBaseDeposit: &historicalBaseDeposit{e: f.Evidence, hash: hash}}
	chain := baseReturnFeeNode(t, q.FeePayer, new(atomic.Uint64))
	if q.AssetID == chainassets.BaseSepoliaETH {
		_, err = svc.PreviewMerchantBaseETHRefund(ctx, chain, "book")
	} else {
		_, err = svc.PreviewMerchantBaseUSDCRefund(ctx, chain, "book")
	}
	if err == nil {
		t.Fatal("quoted unsettled order")
	}
	if _, err = deposit.NewBaseExecution(conn, tx, ledger, node).Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil); err != nil {
		t.Fatal(err)
	}
	var otherRoutes bo.Config
	if q.CombinedBalanceUSD != "" && q.AssetID == baseusdc.AssetID {
		otherRoutes = bo.Config{BaseSepoliaUSDCRefunds: true, BaseSepoliaCombinedETHRefunds: true}
	}
	disabled, err := newMerchantFixtureService(conn, tx, users, client, ns, ledger, otherRoutes)
	if err != nil {
		t.Fatal(err)
	}
	return db, svc, ctx, q, disabled
}

func TestMerchantBaseETHRefundPreview(t *testing.T) {
	db, svc, ctx, q, _ := merchantBaseOrderFixture(t, "merchant_base_eth_refund", readBaseETHOrder(t))
	conn := sqlx.NewSqlConnFromDB(db)
	f := readBaseETHOrder(t)
	chain := baseReturnFeeNode(t, q.FeePayer, new(atomic.Uint64))
	preview := func() (bo.MerchantBaseETHRefundPreview, error) {
		return svc.PreviewMerchantBaseETHRefund(ctx, chain, "book")
	}
	order, err := svc.FindOrder(ctx, "book")
	if err != nil {
		t.Fatal(err)
	}
	if enabled, e := svc.MerchantBaseRefundAsset(ctx, chain, order); e != nil || enabled != chainassets.BaseSepoliaETH {
		t.Fatal("eligible", enabled, e)
	}
	combined := order
	combined.CombinedBaseId.Valid = true
	if enabled, e := svc.MerchantBaseRefundAsset(ctx, chain, combined); e != nil || enabled != "" {
		t.Fatal("combined payment eligibility", enabled, e)
	}
	if _, e := deposit.ReadMerchantBaseRefundSource(ctx, conn, combined, q.MerchantOrderIdx, chainassets.BaseSepoliaETH); e == nil {
		t.Fatal("allowed combined origin")
	}
	for range 2 {
		v, e := preview()
		if e != nil || v.OrderNo != "book" || v.PaymentIdx == "" || v.WalletHint != "0xecd1…86A8" ||
			v.PaidETH != "0.000024652738576038" || v.PrincipalETH != "0.000005" ||
			v.OriginalFeeETH != "0.000005992950122509" || v.ChangeETH != "0.000013659788453529" ||
			v.PrincipalValueUSD != "0.01" || v.QuoteIdx != "" || v.ShortfallUSD != "0.04" || v.ExpiresAt <= time.Now().UnixMilli() {
			t.Fatal(v, e)
		}
		cost := decimal.RequireFromString(v.Fee.EstimateETH)
		if !cost.IsPositive() || cost.GreaterThan(decimal.RequireFromString(v.Fee.BudgetETH)) {
			t.Fatal(v.Fee)
		}
	}
	if _, err = svc.PreviewMerchantBaseETHRefund(ctx, baseReturnFeeNode(t, q.WalletAddress, new(atomic.Uint64)), "book"); err == nil {
		t.Fatal("accepted different sponsor")
	}
	if _, err = svc.PreviewMerchantBaseETHRefund(context.Background(), chain, "book"); err == nil {
		t.Fatal("unauthenticated preview")
	}
	var intact bool
	err = db.QueryRow(`SELECT balance_usd=0.01 AND refund_held_usd=0 AND (SELECT COUNT(*) FROM base_payout)=0 AND (SELECT COUNT(*) FROM ledger_voucher)=1 FROM merchant_payable WHERE merchant_id=1`).Scan(&intact)
	if err != nil || !intact {
		t.Fatal("preview altered money", err)
	}
	for _, tc := range []struct{ bad, undo string }{
		{"UPDATE merchant_base_payment SET refund_atoms='1'", "UPDATE merchant_base_payment SET refund_atoms='13659788453529'"},
		{"UPDATE base_deposit_order SET actual_fee_wei='0'", "UPDATE base_deposit_order SET actual_fee_wei='5992950122509'"},
		{"UPDATE merchant_base_payment SET charged_atoms='0'", "UPDATE merchant_base_payment SET charged_atoms='5992950122509'"},
		{"UPDATE ledger_voucher SET business_id=999", "UPDATE ledger_voucher SET business_id=1"},
		{"UPDATE deposit_quote_confirmation SET snapshot_json=JSON_SET(snapshot_json,'$.WalletAddress','0x1111111111111111111111111111111111111111')", "UPDATE deposit_quote_confirmation SET snapshot_json=JSON_SET(snapshot_json,'$.WalletAddress','" + q.WalletAddress + "')"},
		{"UPDATE base_deposit_order SET signed_wire='0x00'", "UPDATE base_deposit_order SET signed_wire='" + f.Wire + "'"},
	} {
		mustExec(t, db, tc.bad)
		if _, e := preview(); e == nil {
			t.Fatal("accepted", tc.bad)
		}
		mustExec(t, db, tc.undo)
	}
	if _, err = preview(); err != nil {
		t.Fatal("restored original", err)
	}
}

func baseRefundApplication(v bo.MerchantBaseETHRefundPreview) bo.ApplyBaseRefund {
	return bo.ApplyBaseRefund{BalanceUSD: v.BalanceUSD, OrderNo: v.OrderNo, QuoteIdx: v.QuoteIdx, PaymentIdx: v.PaymentIdx, Reason: "return to original payer", PrincipalETH: v.PrincipalETH, PrincipalUSD: v.PrincipalUSD,
		FeeCapETH: v.Fee.BudgetETH, FeeBudgetUSD: v.FeeBudgetUSD, RefundUSDPerETH: v.RefundUSDPerETH}
}

func approveBaseRefund(t *testing.T, svc *bo.Service, ctx context.Context, v bo.ApplyBaseRefund) {
	t.Helper()
	if _, err := svc.ApplyBaseRefund(ctx, v); err != nil {
		t.Fatal("submit refund", err)
	}
	review := bo.ReviewBaseRefund{RefundIdx: v.QuoteIdx, PaymentIdx: v.PaymentIdx, ExpectedState: bo.RefundPending, Decision: bo.Approve, Reason: "verified original payment"}
	if _, err := svc.ReviewBaseRefund(ctx, bo.Actor{Realm: bo.Super}, review); err != nil {
		t.Fatal("approve refund", err)
	}
}

// One archived purchase, one dedicated sponsor nonce. Never pay it again
// when a test database is recreated or the process is restarted.
func TestMerchantBaseETHRefundSepoliaExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_BASE_ETH_REFUND_EXECUTE") != "1" {
		t.Skip("explicit one-time Base Sepolia refund required")
	}
	executeMerchantBaseRefund(t, "eth", 26)
}

func TestMerchantBaseUSDCRefundSepoliaExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_BASE_USDC_REFUND_EXECUTE") != "1" {
		t.Skip("explicit one-time Base Sepolia refund required")
	}
	executeMerchantBaseRefund(t, "usdc", 27)
}

func TestMerchantCombinedBaseETHRefundSepoliaExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_BASE_ETH_REFUND_EXECUTE") != "1" {
		t.Skip("explicit one-time combined refund required")
	}
	executeMerchantBaseRefund(t, "combined-eth", 28)
}

const combinedBaseUSDCOriginalHash = "0x51519b971fff33f6530d5a2695082d77b6a8b7c5b841e879e39672d4fc0a60e0"

func TestMerchantCombinedBaseUSDCRefundSepoliaExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_BASE_USDC_REFUND_EXECUTE") != "1" {
		t.Skip("explicit one-time combined USDC refund required")
	}
	executeMerchantBaseRefund(t, "combined-usdc", 29)
}

func executeMerchantBaseRefund(t *testing.T, coin string, originalNonce uint64) {
	const maxBudget = 10000000000000
	f := readBaseOrder(t, coin)
	db, svc, ctx, q, _ := merchantBaseOrderFixture(t, "base_"+strings.ReplaceAll(coin, "-", "_")+"_pay", f)
	now := time.Now().Unix()
	cfg := chainassets.DepositQuoteConfig{Version: "test-refund", AsOf: now - 10, ValidUntil: now + 3600, BaseETHExecutionWindow: time.Minute, BaseETH: &chainassets.BaseDepositFeeConfig{FeePayer: q.FeePayer, Recipient: q.FeePayer}, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "2400", EstimatedGas: "0"}}}
	if q.AssetID == baseusdc.AssetID {
		cfg.BaseUSDCExecutionWindow = 5 * time.Minute
		cfg.BaseUSDC = cfg.BaseETH
		cfg.Assets = append(cfg.Assets, chainassets.DepositQuoteRate{AssetID: baseusdc.AssetID, USDPerCoin: "1.02", EstimatedGas: "0"})
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 20 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: os.Getenv("DEXWALLET_TEST_BASE_MERCHANT_QUOTE_RPC")}}, DepositQuotes: &cfg}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	if n, e := chain.PendingBaseNonce(ctx, q.FeePayer); e != nil || n != originalNonce {
		t.Fatal("one-time refund nonce unavailable", n, e)
	}
	raw, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_BASE_DEPOSIT_KEY_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	var keys struct{ Sponsor string }
	if json.Unmarshal(raw, &keys) != nil {
		t.Fatal("dedicated test key required")
	}
	key, err := crypto.HexToECDSA(strings.TrimPrefix(keys.Sponsor, "0x"))
	if err != nil || !strings.EqualFold(crypto.PubkeyToAddress(key.PublicKey).Hex(), "0xa59c992aa84657df4ebff6f04e11a1632f6db1fa") || !strings.EqualFold(q.WalletAddress, "0xecd14f7586f5053cecae148ae26309c2277d86a8") {
		t.Fatal("wrong test accounts")
	}
	mustExec(t, db, "UPDATE merchant_payable SET balance_usd=1")
	mustExec(t, db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
	var v bo.ApplyBaseRefund
	if q.AssetID == baseusdc.AssetID {
		x, e := svc.PreviewMerchantBaseUSDCRefund(ctx, chain, "book")
		if e != nil || x.PrincipalUSDC != "0.010205" || x.RefundUSDPerUSDC != "1.02" || x.Contract != baseusdc.SepoliaContract {
			t.Fatal("outside dedicated USDC refund", x, e)
		}
		v = baseUSDCRefundApplication(x)
	} else {
		x, e := svc.PreviewMerchantBaseETHRefund(ctx, chain, "book")
		if e != nil || x.PrincipalETH != "0.000005" {
			t.Fatal("outside dedicated ETH refund", x, e)
		}
		v = baseRefundApplication(x)
	}
	if v.QuoteIdx == "" || v.PrincipalUSD != "0.01" || v.RefundUSDPerETH != "2400" || decimal.RequireFromString(v.FeeCapETH).Shift(18).GreaterThan(decimal.NewFromInt(maxBudget)) {
		t.Fatal("outside dedicated refund", v)
	}
	if strings.HasPrefix(coin, "combined-") {
		source := combinedBaseETHOriginalHash
		if coin == "combined-usdc" {
			source = combinedBaseUSDCOriginalHash
		}
		if v.BalanceUSD != "0.01" || f.tx.Hash().Hex() != source {
			t.Fatal("wrong combination refund source")
		}
	}
	approveBaseRefund(t, svc, ctx, v)
	exec := svc.BasePayouts()
	r, err := exec.Sign(ctx, chain, v.QuoteIdx, "", key, big.NewInt(maxBudget))
	if err != nil {
		t.Fatal(err)
	}
	var nonce string
	if err = db.QueryRow("SELECT nonce FROM base_payout WHERE id=?", r.PayoutId.Int64).Scan(&nonce); err != nil || nonce != strconv.FormatUint(originalNonce, 10) {
		t.Fatal("incorrect signed nonce", nonce, err)
	}
	hash := r.PayoutHash
	t.Logf("refund=%s principal_atoms=%s cap_wei=%s quote=%s", hash, r.PrincipalAtoms, r.FeeCapWei, v.QuoteIdx)
	deadline := time.Now().Add(55 * time.Minute)
	for {
		if time.Now().After(deadline) {
			t.Fatal("finality pending for original hash", hash, err)
		}
		r, err = exec.Advance(ctx, chain, v.QuoteIdx, hash)
		if err == nil && r.State != bo.BaseRefundPaying {
			break
		}
		if err != nil && !errors.Is(err, chainreceipt.ErrUnconfirmed) && !errors.Is(err, chainsend.ErrOutcomeUnknown) {
			t.Log("track original", err)
		}
		time.Sleep(15 * time.Second)
	}
	if r.State != bo.RefundCompleted || !r.VoucherId.Valid {
		t.Fatal("not settled", r.State)
	}
	again, err := exec.Advance(ctx, chain, v.QuoteIdx, hash)
	if err != nil || again.VoucherId != r.VoucherId {
		t.Fatal("refund replay", err)
	}
	var fee string
	if err = db.QueryRow("SELECT actual_wei FROM merchant_base_refund_attempt WHERE payout_id=?", r.PayoutId.Int64).Scan(&fee); err != nil {
		t.Fatal(err)
	}
	if q.AssetID == baseusdc.AssetID {
		var logIndex int
		if err = db.QueryRow("SELECT transfer_log_index FROM base_payout WHERE id=? AND wei_amount='0' AND token_atoms='10205'", r.PayoutId.Int64).Scan(&logIndex); err != nil {
			t.Fatal("USDC receipt", err)
		}
		t.Logf("USDC transfer log=%d", logIndex)
	}
	if q.CombinedBalanceUSD != "" {
		checkCombinedBaseRefund(t, db, "1", "0.98", "0", 1)
	}
	t.Logf("confirmed=%s fee_wei=%s principal_usd=%s fee_usd=%s voucher=%d", hash, fee, r.PrincipalUsd, r.ChargedFeeUsd.Decimal, r.VoucherId.Int64)
}
