//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type originalBaseETHOrder struct {
	Quote           chainassets.DepositPreview
	Signature, Wire string
	Evidence        chainassets.BaseEvidence
	tx              types.Transaction
}

func readBaseETHOrder(t *testing.T) *originalBaseETHOrder {
	t.Helper()
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/base-merchant-eth.json")
	if err != nil {
		t.Fatal(err)
	}
	var f originalBaseETHOrder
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
	v, err := chain.EstimateMerchantBaseETHRefund(ctx, 1, q, terms.Principal)
	if err != nil {
		t.Fatal(err)
	}
	if v.Rate.String() != "2400" || terms.Principal.String() != "0.000005" || !v.Expires.After(time.Now()) || v.Fee.EstimateETH == "0" {
		t.Fatal(v)
	}
	t.Logf("verified=%s principal_eth=%s block=%s fee_eth=%s cap_eth=%s fee_usd=%s cap_usd=%s", f.tx.Hash().Hex(), terms.Principal, v.BlockHash, v.Fee.EstimateETH, v.Fee.BudgetETH, v.Fee.EstimateUSD, v.Fee.BudgetUSD)
}

func TestMerchantBaseETHRefundPreview(t *testing.T) {
	f := readBaseETHOrder(t)
	q := f.Quote
	db, users := userDatabase(t, "merchant_base_eth_refund")
	seedBaseMerchant(t, db)
	client := redis.NewClient(&redis.Options{Addr: testenv.RedisAddress, Password: os.Getenv("DEXWALLET_REDIS_PASSWORD")})
	defer client.Close()
	ns := testRun.Name("redis", "merchant_base_eth_refund")
	ctx := merchantRefundContext(t, context.Background(), merchantSolFixture{db: db, ns: ns})
	conn, tx := sqlx.NewSqlConnFromDB(db), transaction.New(db)
	ledger := account.New(am.NewUserAccountModel(conn))
	svc, err := newMerchantFixtureService(conn, tx, users, client, ns, ledger, false)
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
	hash := f.tx.Hash().Hex()
	mustExec(t, db, `INSERT INTO base_deposit_order(asset_id,quote_idx,user_signature,accepted_at,state,sponsor,sponsor_nonce,signed_wire,tx_hash)
 VALUES(?,?,?,?,'signed',?,?,?,?)`, q.AssetID, q.QuoteIdx, f.Signature, at, q.FeePayer, f.tx.Nonce(), f.Wire, hash)
	node := merchantBaseHistory{historicalBaseDeposit: &historicalBaseDeposit{e: f.Evidence, hash: hash}}
	chain := baseReturnFeeNode(t, q.FeePayer, new(atomic.Uint64))
	preview := func() (bo.MerchantBaseETHRefundPreview, error) {
		return svc.PreviewMerchantBaseETHRefund(ctx, chain, "book")
	}
	if _, err = preview(); err == nil {
		t.Fatal("quoted unsettled order")
	}
	if _, err = deposit.NewBaseExecution(conn, tx, ledger, node).Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil); err != nil {
		t.Fatal(err)
	}
	order, err := svc.FindOrder(ctx, "book")
	if err != nil {
		t.Fatal(err)
	}
	if enabled, e := svc.BaseETHRefundPreviewAvailable(ctx, chain, order); e != nil || !enabled {
		t.Fatal("eligible", enabled, e)
	}
	combined := order
	combined.CombinedBaseId.Valid = true
	if enabled, e := svc.BaseETHRefundPreviewAvailable(ctx, chain, combined); e != nil || enabled {
		t.Fatal("combined payment eligibility", enabled, e)
	}
	if _, e := deposit.ReadMerchantBaseETHRefundSource(ctx, conn, combined, q.MerchantOrderIdx); e == nil {
		t.Fatal("allowed combined origin")
	}
	for range 2 {
		v, e := preview()
		if e != nil || v.OrderNo != "book" || v.PaymentIdx == "" || v.WalletHint != "0xecd1…86A8" ||
			v.PaidETH != "0.000024652738576038" || v.PrincipalETH != "0.000005" ||
			v.OriginalFeeETH != "0.000005992950122509" || v.ChangeETH != "0.000013659788453529" ||
			v.PrincipalValueUSD != "0.01" || v.ExpiresAt <= time.Now().UnixMilli() {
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
