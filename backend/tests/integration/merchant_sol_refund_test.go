//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/mr-tron/base58"
)

func refundPricing(t *testing.T, endpoint, payer, recipient, price string) *chainassets.Service {
	t.Helper()
	return refundPricingWithMint(t, endpoint, payer, recipient, price, "")
}

func refundPricingWithMint(t *testing.T, endpoint, payer, recipient, price, mint string) *chainassets.Service {
	t.Helper()
	now := time.Now().Unix()
	config := chainassets.Config{
		Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: endpoint}}, Timeout: 15 * time.Second,
		DepositQuotes: &chainassets.DepositQuoteConfig{
			Version: "merchant-sol-refund-fixture", AsOf: now - 20, ValidUntil: now + 300,
			SolanaSOL: &chainassets.SolanaDepositFeeConfig{Recipient: recipient, FeePayer: payer}, SolanaSOLReviewAfter: 10 * time.Minute,
			Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.SolanaDevnetSOL, USDPerCoin: price, EstimatedGas: "0"}},
		},
	}
	config.DepositQuotes.SolanaUSDC = config.DepositQuotes.SolanaSOL
	config.DepositQuotes.SolanaUSDCReviewAfter = time.Minute
	config.DepositQuotes.Assets = append(config.DepositQuotes.Assets, chainassets.DepositQuoteRate{AssetID: chainassets.SolanaDevnetUSDC, USDPerCoin: "1.01", EstimatedGas: "0"})
	if mint != "" {
		config.Networks[0].TestUSDTContract = mint
		config.DepositQuotes.SolanaTestUSDT = config.DepositQuotes.SolanaSOL
		config.DepositQuotes.SolanaTestUSDTReviewAfter = time.Minute
		config.DepositQuotes.Assets = append(config.DepositQuotes.Assets, chainassets.DepositQuoteRate{AssetID: chainassets.SolanaDevnetTestUSDTPrefix + mint, USDPerCoin: "1.02", EstimatedGas: "0"})
	}
	chain, err := chainassets.New(config, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(chain.Close)
	return chain
}

// The digest pins the public 6.5 receipt. No private key, signing or submission.
func TestMerchantSolRefundDevnetPreview(t *testing.T) {
	file := os.Getenv("DEXWALLET_TEST_MERCHANT_SOL_REFUND_RECEIPT")
	if file == "" {
		t.Skip("requires archived 6.5 Devnet getTransaction response")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Result struct {
			Transaction []string
			Slot        int64
		}
	}
	if json.Unmarshal(raw, &record) != nil || len(record.Result.Transaction) != 2 || record.Result.Transaction[1] != "base64" || record.Result.Slot != 528193648 {
		t.Fatal("unexpected Devnet receipt")
	}
	wire, err := base64.StdEncoding.DecodeString(record.Result.Transaction[0])
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(wire)) != "3221e5e916718949c83a602e68d81cd7aa6568af37ddc071d867118aaeaffb7d" {
		t.Fatal("not the original merchant wire")
	}
	const quote = "41c28183b6b51d1b764e94f63160ca36"
	msg := wire[129:]
	q := chainassets.DepositPreview{
		AssetID: chainassets.SolanaDevnetSOL, GasAssetID: chainassets.SolanaDevnetSOL, WalletFeePreview: true,
		MerchantOrderIdx: "04677764173951804", QuoteIdx: quote, SolOrderIdx: quote,
		WalletAddress: "9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf",
		FeePayer:      "DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN", Recipient: "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5",
		SolMessage: base64.StdEncoding.EncodeToString(msg), MessageSHA256: fmt.Sprintf("%x", sha256.Sum256(msg)),
		USDPerCoin: "100", GasUSDPerCoin: "100", TargetUSD: "0.01", EstimatedGas: "0.00001", MaxGas: "0.00001", GasUSD: "0.001", PayQuantity: "0.00011",
	}
	chain := refundPricing(t, "https://api.devnet.solana.com", q.FeePayer, q.Recipient, "120")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p, estimate, err := chain.QuoteMerchantSOLRefund(ctx, 1, q, base58.Encode(wire[65:129]), base58.Encode(wire[1:65]), record.Result.Slot)
	if err != nil {
		t.Fatal(err)
	}
	if p.Principal.String() != "0.0001" || estimate.Fee <= 0 || estimate.Funding != 0 {
		t.Fatal(p, estimate)
	}
	t.Logf("Devnet slot=%d verified principal=%s SOL, original fee=%d lamports, new fee=%d lamports, fixture USD/SOL=%s", record.Result.Slot, p.Principal, p.Terms.FeeLamports, estimate.Fee, estimate.Rate)
}

func merchantRefundContext(t *testing.T, ctx context.Context, f merchantSolFixture) context.Context {
	t.Helper()
	mustExec(t, f.db, "UPDATE merchant_user SET must_change_password=0 WHERE id=1")
	if err := testRun.Record("redis", f.ns+":backoffice:account:merchant:1"); err != nil {
		t.Fatal(err)
	}
	return bo.WithAuthorization(ctx, bo.Authorization{Actor: bo.Actor{ID: 1, Version: 1, Realm: bo.Merchant}})
}

type merchantRefundNode struct {
	collectorAlreadyOpen                                       bool
	mint                                                       string
	principal, gross                                           int
	endpoint, treasury, recipient, source, sponsorSig, userSig string
	mode                                                       atomic.Value
	calls                                                      atomic.Int64
}

func merchantRefundRPC(t *testing.T, f merchantSolFixture, capLamports int64) *merchantRefundNode {
	switch f.asset {
	case merchantTestUSDT:
		return merchantRefundRPCWithAmounts(t, f, capLamports, 10205, 11225, true)
	case chainassets.SolanaDevnetUSDC:
		return merchantRefundRPCWithAmounts(t, f, capLamports, 10310, 11340, false)
	default:
		return merchantRefundRPCWithAmounts(t, f, capLamports, 5556, 15556, false)
	}
}

func merchantRefundRPCWithAmounts(t *testing.T, f merchantSolFixture, capLamports int64, principal, gross int, collectorAlreadyOpen bool) *merchantRefundNode {
	node := &merchantRefundNode{principal: principal, gross: gross, collectorAlreadyOpen: collectorAlreadyOpen}
	node.mint, _ = chainassets.SolanaTokenMint(f.asset)
	t.Helper()
	var message string
	if err := f.db.QueryRow(`SELECT o.tx_signature,o.user_signature,o.message_base64,JSON_UNQUOTE(JSON_EXTRACT(q.snapshot_json,'$.Recipient'))
   FROM sol_deposit_order o JOIN deposit_quote_confirmation q USING(quote_idx)`).Scan(&node.sponsorSig, &node.userSig, &message, &node.recipient); err != nil {
		t.Fatal(err)
	}
	sig, _ := base58.Decode(node.sponsorSig)
	user, _ := base58.Decode(node.userSig)
	msg, _ := base64.StdEncoding.DecodeString(message)
	wire := append(append(append([]byte{2}, sig...), user...), msg...)
	node.source = base58.Encode(f.payer.Public().(ed25519.PublicKey))
	node.treasury = base58.Encode(f.sponsor.Public().(ed25519.PublicKey))
	node.mode.Store("normal")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		node.calls.Add(1)
		var req struct {
			Method string
			Params []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var result any
		fault := node.mode.Load().(string)
		switch req.Method {
		case "getGenesisHash":
			result = "EtWTRABZaYq6iMfeYKouRu166VU2xqa1wcaWoxPkrZBG"
		case "getSignatureStatuses":
			if !strings.Contains(string(req.Params[0]), node.sponsorSig) {
				t.Error("wrong payment signature")
			}
			result = map[string]any{"context": map[string]int{"slot": 125}, "value": []any{map[string]any{"slot": 123, "confirmationStatus": "finalized", "err": nil}}}
		case "getTransaction":
			if fault == "missing" {
				break
			}
			if node.mint != "" {
				result = node.tokenReceipt(wire, fault)
				break
			}
			amount := gross
			if fault == "short" {
				amount--
			}
			encoded := base64.StdEncoding.EncodeToString(wire)
			if fault == "other" {
				encoded = message
			}
			result = map[string]any{"slot": 123, "transaction": []string{encoded, "base64"}, "meta": map[string]any{"err": nil, "fee": 10000,
				"preBalances": []int{100000, 100000, 100000, 1, 1}, "postBalances": []int{90000, 100000 - gross, 100000 + amount, 1, 1}}}
		case "getLatestBlockhash":
			result = map[string]any{"context": map[string]int{"slot": 1000}, "value": chainassets.SolanaBlock{Blockhash: "F1VvomZpGxaB9taEwSuT1WwAaqP99RYjQXoEkodmvxhA", LastValidBlockHeight: 500}}
		case "getFeeForMessage":
			var encoded string
			if err := json.Unmarshal(req.Params[0], &encoded); err != nil {
				t.Error(err)
				return
			}
			refundMsg, _ := base64.StdEncoding.DecodeString(encoded)
			if node.mint != "" {
				node.checkTokenMessage(t, refundMsg, fault)
			} else if len(refundMsg) < 12 || binary.LittleEndian.Uint64(refundMsg[len(refundMsg)-8:]) != uint64(principal) {
				t.Error("refund includes original Gas or price conversion")
			}
			result = map[string]any{"context": map[string]int{"slot": 1000}, "value": capLamports}
		case "getMultipleAccounts":
			if node.mint != "" && strings.Contains(string(req.Params[1]), "jsonParsed") {
				result = node.tokenAccounts(fault)
				break
			}
			var addresses []string
			if json.Unmarshal(req.Params[0], &addresses) != nil || len(addresses) != 2 || addresses[0] != node.treasury || addresses[1] != node.source {
				t.Error("unverified refund wallet")
			}
			wallet := map[string]any{"owner": "11111111111111111111111111111111", "executable": false, "space": 0, "lamports": 1000000000}
			dst := map[string]any{"owner": wallet["owner"], "executable": fault == "program", "space": 0, "lamports": 1000000000}
			if fault == "rent" {
				dst = nil
			}
			result = map[string]any{"context": map[string]int{"slot": 1000}, "value": []any{wallet, dst}}
		case "getMinimumBalanceForRentExemption":
			result = 754475
		default:
			t.Error("unexpected RPC", req.Method)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	t.Cleanup(srv.Close)
	node.endpoint = srv.URL
	return node
}

func TestMerchantSolRefundPreview(t *testing.T) {
	withMerchantSolFixture(t, false, false, chainassets.SolanaDevnetSOL, "_refund", func(f merchantSolFixture, t *testing.T, ctx context.Context, n int) {
		f.checkOrder(t, ctx, n)
		ctx = merchantRefundContext(t, ctx, f)
		node := merchantRefundRPC(t, f, 5000)
		chain := refundPricing(t, node.endpoint, node.treasury, node.recipient, "3600")
		preview := func() (bo.MerchantSolRefundPreview, error) {
			return f.service.PreviewMerchantSolRefund(ctx, chain, "book-1")
		}
		order, err := f.service.FindOrder(ctx, "book-1")
		if err != nil {
			t.Fatal(err)
		}
		if asset, err := f.service.MerchantSolanaRefundAsset(ctx, chain, order); err != nil || asset != chainassets.SolanaDevnetSOL {
			t.Fatal("not offered", err)
		}
		for range 2 {
			v, err := preview()
			if err != nil || v.QuoteIdx != "" || v.PrincipalSOL != "0.000005556" || v.PaidSOL != "0.000015556" || v.OriginalGasSOL != "0.00001" ||
				v.OriginalUSDPerSOL != "1800" || v.RefundUSDPerSOL != "3600" || v.PrincipalValueUSD != "0.0200016" || v.NetworkFeeSOL != "0.000005" ||
				v.NetworkFeeUSD != "0.018" || v.FeeCapUSD != "0.01" || v.EstimatedDebitUSD != "0.03" || v.AvailableUSD != "0.01" || v.ShortfallUSD != "0.02" ||
				v.WalletHint != node.source[:5]+"…"+node.source[len(node.source)-5:] || v.ExpiresAt <= time.Now().UnixMilli() {
				t.Fatal(v, err)
			}
		}
		var unchanged bool
		if err := f.db.QueryRow(`SELECT balance_usd=0.01 AND refund_held_usd=0 AND (SELECT COUNT(*) FROM solana_payout)=0
 AND (SELECT COUNT(*) FROM merchant_balance_refund)=0 AND (SELECT COUNT(*) FROM merchant_order WHERE state='paid')=1 FROM merchant_payable`).Scan(&unchanged); err != nil || !unchanged {
			t.Fatal("preview changed settlement", err)
		}
		for _, fault := range []string{"missing", "short", "other", "program", "rent"} {
			node.mode.Store(fault)
			if _, err := preview(); err == nil {
				t.Fatalf("accepted %s", fault)
			}
		}
		node.mode.Store("normal")
		before := node.calls.Load()
		mustExec(t, f.db, "UPDATE sol_deposit_order SET user_signature=tx_signature")
		if _, err := preview(); err == nil {
			t.Fatal("tampered wallet signature")
		}
		mustExec(t, f.db, "UPDATE sol_deposit_order SET user_signature=?,tx_signature=?", node.userSig, node.userSig)
		if _, err := preview(); err == nil {
			t.Fatal("tampered sponsor signature")
		}
		mustExec(t, f.db, "UPDATE sol_deposit_order SET tx_signature=?,credited_usd=0.02", node.sponsorSig)
		if _, err := preview(); err == nil {
			t.Fatal("wrong credited USD")
		}
		if node.calls.Load() != before {
			t.Fatal("invalid original order triggered an external request")
		}
		mustExec(t, f.db, "UPDATE sol_deposit_order SET credited_usd=0.01")
		mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=0.03")
		low, err := f.service.PreviewMerchantSolRefund(ctx, refundPricing(t, node.endpoint, node.treasury, node.recipient, "900"), "book-1")
		if err != nil || low.PrincipalValueUSD != "0.0050004" || low.QuoteIdx != "" || low.FeeCapUSD != "0.00" {
			t.Fatal(low, err)
		}
		newRequest := func() bo.ApplySolRefund {
			t.Helper()
			v, err := preview()
			if err != nil || v.QuoteIdx == "" || v.PrincipalUSD != "0.02" || v.ShortfallUSD != "0.00" {
				t.Fatal(v, err)
			}
			return bo.ApplySolRefund{OrderNo: v.OrderNo, PaymentIdx: v.PaymentIdx, QuoteIdx: v.QuoteIdx, PrincipalSOL: v.PrincipalSOL, PrincipalUSD: v.PrincipalUSD, FeeCapSOL: v.NetworkFeeSOL, FeeCapUSD: v.FeeCapUSD, RefundUSDPerSOL: v.RefundUSDPerSOL, Reason: "duplicate"}
		}
		checkHeld := func(amount, refundState string) {
			t.Helper()
			var ok bool
			err := f.db.QueryRow(`SELECT balance_usd=0.03 AND refund_held_usd=? AND (SELECT COUNT(*) FROM solana_payout)=0 AND
   (SELECT COUNT(*) FROM merchant_order WHERE state='paid')=1 FROM merchant_payable`, amount).Scan(&ok)
			if err != nil || !ok {
				t.Fatal("reservation or settlement differs", amount, err)
			}
			// Original gross order value stays distinct from the re-priced principal and fee hold.
			dashboard, err := f.service.OwnMerchantDashboard(ctx, bo.Actor{ID: 1, Version: 1, Realm: bo.Merchant})
			if err != nil || dashboard.RefundHeld.StringFixed(2) != amount {
				t.Fatal("dashboard hold", dashboard, err)
			}
			rows, err := f.service.OrderList(ctx, 1, bo.OrderFilter{View: bo.OrderViewRefunding})
			if err != nil || int64(len(rows)) != dashboard.RefundingCount {
				t.Fatal("dashboard list", err)
			}
			if refundState == "" {
				if len(rows) != 0 || !dashboard.Refunding.IsZero() {
					t.Fatal("rejected or unsubmitted refund counted", dashboard)
				}
			} else if len(rows) != 1 || rows[0].RefundState != refundState || rows[0].Id != order.Id || !rows[0].PostedAt.Valid || dashboard.Refunding.StringFixed(2) != "0.01" {
				t.Fatal("refund amount must reflect the original order", dashboard)
			}
		}
		failApply := func(req bo.ApplySolRefund) {
			t.Helper()
			if _, err := f.service.ApplySolRefund(ctx, req); err == nil {
				t.Fatal("accepted invalid application", req)
			}
		}
		expired := newRequest()
		mustExec(t, f.db, "UPDATE merchant_sol_refund SET expires_at=UTC_TIMESTAMP(6)")
		failApply(expired)
		checkHeld("0.00", "")
		req, other := newRequest(), newRequest()
		changed := req
		changed.FeeCapUSD = "0.00"
		failApply(changed)
		changed = req
		changed.OrderNo = "book-2"
		failApply(changed)
		mustExec(t, f.db, "UPDATE merchant_payable SET refund_held_usd=0.01")
		failApply(req)
		checkHeld("0.01", "")
		mustExec(t, f.db, "UPDATE merchant_payable SET refund_held_usd=0")
		admin := bo.Actor{Realm: bo.Super}
		if rows, err := f.service.SolRefunds(ctx, admin, bo.QueuePage{Page: 1}); err != nil || len(rows) != 0 {
			t.Fatal("drafts visible to reviewer", err)
		}
		if _, err := f.service.SolRefunds(ctx, bo.Actor{Realm: bo.Merchant, ID: 1}, bo.QueuePage{Page: 1}); err == nil {
			t.Fatal("merchant can review")
		}
		errs := make(chan error, 2)
		for range 2 {
			go func() { _, e := f.service.ApplySolRefund(ctx, req); errs <- e }()
		}
		for range 2 {
			if e := <-errs; e != nil {
				t.Fatal(e)
			}
		}
		checkHeld("0.03", bo.RefundPending)
		checkRefundStatement(t, ctx, f.service, "0.03", 0)
		failApply(other)
		if _, err := preview(); err == nil {
			t.Fatal("second active refund")
		}
		rows, err := f.service.SolRefunds(ctx, admin, bo.QueuePage{Page: 1})
		if err != nil || len(rows) != 1 || rows[0].State != bo.RefundPending || rows[0].Recipient != node.source || rows[0].PaymentSignature != node.sponsorSig || rows[0].PrincipalLamports != 5556 || rows[0].FeeCapLamports != 5000 {
			t.Fatal(rows, err)
		}
		review := bo.ReviewSolRefund{RefundIdx: req.QuoteIdx, PaymentIdx: req.PaymentIdx, ExpectedState: bo.RefundPending, Decision: bo.RejectRefund, Reason: "declined"}
		for range 2 {
			if r, e := f.service.ReviewSolRefund(ctx, admin, review); e != nil || r.State != bo.RefundRejected {
				t.Fatal(r, e)
			}
		}
		checkHeld("0.00", "")
		failApply(other)
		retry := newRequest()
		if _, err := f.service.ApplySolRefund(ctx, retry); err != nil {
			t.Fatal(err)
		}
		review.RefundIdx = retry.QuoteIdx
		review.Decision, review.Reason = bo.Approve, "verified"
		mustExec(t, f.db, "UPDATE sol_deposit_order SET user_signature=tx_signature")
		if _, e := f.service.ReviewSolRefund(ctx, admin, review); e == nil {
			t.Fatal("approved changed payer signature")
		}
		mustExec(t, f.db, "UPDATE sol_deposit_order SET user_signature=?", node.userSig)
		mustExec(t, f.db, "UPDATE merchant_payable SET refund_held_usd=0.02")
		if _, e := f.service.ReviewSolRefund(ctx, admin, review); e == nil {
			t.Fatal("approved without full reservation")
		}
		mustExec(t, f.db, "UPDATE merchant_payable SET refund_held_usd=0.03")
		for range 2 {
			if r, e := f.service.ReviewSolRefund(ctx, admin, review); e != nil || r.State != bo.SolRefundApproved {
				t.Fatal(r, e)
			}
		}
		checkHeld("0.03", bo.SolRefundApproved)
		review.Decision, review.Reason = bo.RejectRefund, "cancel before signature"
		if _, e := f.service.ReviewSolRefund(ctx, admin, review); e == nil {
			t.Fatal("stale rejection released approved reservation")
		}
		checkHeld("0.03", bo.SolRefundApproved)
		review.ExpectedState = bo.SolRefundApproved
		if _, e := f.service.ReviewSolRefund(ctx, admin, review); e != nil {
			t.Fatal(e)
		}
		checkHeld("0.00", "")
		checkRefundStatement(t, ctx, f.service, "0", 0)
	})
}

func TestMerchantSolRefundMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "sol_refund_downgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(100); err != nil {
		t.Fatal(err)
	}
	seedBaseMerchant(t, db)
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
 VALUES(1,'book','Shop','Book',10,15,'chain',?,'https://example.test','paid',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE)`, strings.Repeat("b", 32))
	mustExec(t, db, "INSERT INTO merchant_payable(merchant_id,balance_usd,refund_held_usd) VALUES(1,12,12)")
	const insert = `INSERT INTO merchant_sol_refund(order_id,previous_id,active_order_id,state,payment_signature,sender,recipient,principal_lamports,
 fee_cap_lamports,usd_per_sol,principal_usd,fee_cap_usd,expires_at,submitted_at,reason)
 VALUES(1,0,1,'pending','signature','platform','payer',100000000,5000,'120',12,0,UTC_TIMESTAMP(6)+INTERVAL 1 MINUTE,UTC_TIMESTAMP(6),'requested')`
	mustExec(t, db, insert)
	if _, err := db.Exec(insert); err == nil || !strings.Contains(err.Error(), "uk_sol_refund_active") {
		t.Fatal("allowed competing SOL refunds", err)
	}
	if err = m.Migrate(99); err == nil || !strings.Contains(err.Error(), "ck_sol_refund_rollback") {
		t.Fatal("unprotected SOL refund downgrade", err)
	}
	var held bool
	if err = db.QueryRow(`SELECT r.state='pending' AND p.refund_held_usd=r.principal_usd+r.fee_cap_usd FROM merchant_sol_refund r
 JOIN merchant_order o ON o.id=r.order_id JOIN merchant_payable p ON p.merchant_id=o.merchant_id`).Scan(&held); err != nil || !held {
		t.Fatal("lost SOL refund reservation", err)
	}
}
