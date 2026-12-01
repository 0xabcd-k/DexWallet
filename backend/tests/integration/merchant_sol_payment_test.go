//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/auth"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	transferlogic "github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type merchantTestNetwork struct {
	*chainassets.Service
	failed, seen bool
}

func (n *merchantTestNetwork) SubmitSolDeposit(context.Context, []byte) error {
	n.seen = true
	return errLostDevnetAck
}
func (n *merchantTestNetwork) ObserveSolDeposit(context.Context, []byte, chainassets.SolDepositTerms) (chainassets.SolDepositObservation, error) {
	if !n.seen {
		return chainassets.SolDepositObservation{}, nil
	}
	return chainassets.SolDepositObservation{Seen: true, Finalized: true, Failed: n.failed, Slot: 123, Fee: 10000}, nil
}

func TestMerchantSolSettlement(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failed bool
	}{{"success", false}, {"failure", true}} {
		t.Run(tc.name, func(t *testing.T) { merchantSolOrder(t, false, tc.failed) })
	}
}
func TestMerchantSolDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_SOL_EXECUTE") != "1" {
		t.Skip("requires explicit testnet merchant transfer")
	}
	merchantSolOrder(t, true, false)
}

func merchantSolOrder(t *testing.T, live, failed bool) {
	t.Helper()
	const recipient = "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5"
	var payer, sponsor ed25519.PrivateKey
	endpoint := "https://api.devnet.solana.com"
	if live {
		raw, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_MERCHANT_SOL_KEYS"))
		if err != nil {
			t.Fatal(err)
		}
		defer clear(raw)
		var keys struct{ User, Sponsor ed25519.PrivateKey }
		if json.Unmarshal(raw, &keys) != nil || len(keys.User) != 64 || len(keys.Sponsor) != 64 {
			t.Fatal("dedicated Devnet test keys required")
		}
		payer, sponsor = keys.User, keys.Sponsor
		if base58.Encode(payer.Public().(ed25519.PublicKey)) != "9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf" || base58.Encode(sponsor.Public().(ed25519.PublicKey)) != "DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN" {
			t.Fatal("unexpected Devnet identities")
		}
	} else {
		_, payer, _ = ed25519.GenerateKey(rand.Reader)
		_, sponsor, _ = ed25519.GenerateKey(rand.Reader)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Method string }
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				return
			}
			var result any
			switch req.Method {
			case "getGenesisHash":
				result = "EtWTRABZaYq6iMfeYKouRu166VU2xqa1wcaWoxPkrZBG"
			case "getBlockHeight":
				result = 100
			case "getLatestBlockhash":
				result = map[string]any{"value": chainassets.SolanaBlock{Blockhash: "F1VvomZpGxaB9taEwSuT1WwAaqP99RYjQXoEkodmvxhA", LastValidBlockHeight: 500}}
			case "getFeeForMessage":
				result = map[string]any{"context": map[string]int{"slot": 100}, "value": 10000}
			case "simulateTransaction":
				result = map[string]any{"context": map[string]int{"slot": 100}, "value": map[string]any{"err": nil}}
			default:
				t.Error(req.Method)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
		}))
		defer srv.Close()
		endpoint = srv.URL
	}
	defer clear(payer)
	defer clear(sponsor)
	resource := "merchant_sol_ok"
	if failed {
		resource = "merchant_sol_fail"
	}
	if live {
		resource = "merchant_sol_live"
	}
	db, users := userDatabase(t, resource)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	mustExec(t, db, "INSERT INTO merchant_user(email,password_hash) VALUES('shop@example.test','unused')")
	mustExec(t, db, "INSERT INTO merchant_enterprise(main_account_id) VALUES(1)")
	mustExec(t, db, "INSERT INTO merchant_profile(enterprise_id,state,revision,details_json) VALUES(1,'active',1,'{}')")
	const token = "0123456789abcdef0123456789abcdef"
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) VALUES(1,'book','Shop','Book',0.01,15,'chain,balance',?,'https://example.test','open',TIMESTAMPADD(MINUTE,15,UTC_TIMESTAMP(3)))`, token)
	conn, tx := sqlx.NewSqlConnFromDB(db), transaction.New(db)
	ledger := account.New(accounts.NewUserAccountModel(conn))
	client := redis.NewClient(&redis.Options{Addr: testenv.RedisAddress, Password: os.Getenv("DEXWALLET_REDIS_PASSWORD")})
	defer client.Close()
	ns := testRun.Name("redis", resource)
	service, err := bo.New(bo.Config{AdminSecret: strings.Repeat("a", 32), MerchantSecret: strings.Repeat("m", 32)}, auth.Config{Secret: strings.Repeat("s", 32)}, conn, tx, users, nil, client, ns, strings.Repeat("i", 32), nil, ledger, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	now := time.Now().Unix()
	route := &chainassets.SolanaDepositFeeConfig{Recipient: recipient, FeePayer: base58.Encode(sponsor.Public().(ed25519.PublicKey))}
	config := &chainassets.DepositQuoteConfig{Version: "merchant-devnet-fixture", AsOf: now - 20, ValidUntil: now + 300, SolanaSOL: route, SolanaSOLReviewAfter: 10 * time.Minute, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.SolanaDevnetSOL, USDPerCoin: "100", EstimatedGas: "0"}}}
	chain, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: endpoint}}, DepositQuotes: config, Timeout: 20 * time.Second}, chainassets.NewRedisLimiter(client, ns, 30))
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	q, err := service.QuoteSol(ctx, chain, actor, token, base58.Encode(payer.Public().(ed25519.PublicKey)))
	if err != nil {
		t.Fatal(err)
	}
	terms, err := q.MerchantSolTerms()
	if err != nil || terms.GrossLamports != 110000 || terms.FeeLamports != 10000 {
		t.Fatal("unexpected transfer budget", err)
	}
	msg, err := base64.StdEncoding.DecodeString(q.SolMessage)
	if err != nil {
		t.Fatal(err)
	}
	signature := base58.Encode(ed25519.Sign(payer, msg))
	if _, err = deposit.NewConfirmations(conn, client, ns).Get(ctx, 1, q.QuoteIdx); err == nil {
		t.Fatal("merchant quote visible to deposits")
	}
	if _, err = service.AuthorizeSol(ctx, chain, actor, token, q.QuoteIdx, base58.Encode(ed25519.Sign(payer, []byte("another order")))); err == nil {
		t.Fatal("accepted signature for another order")
	}
	for range 2 {
		row, err := service.AuthorizeSol(ctx, chain, actor, token, q.QuoteIdx, signature)
		if err != nil || row.State != bo.OrderProcessing {
			t.Fatal("signature admission", err)
		}
	}
	checkUsed := func(want string) {
		t.Helper()
		u, err := users.FindUserByID(ctx, actor.UserID)
		if err != nil {
			t.Fatal(err)
		}
		p, _, err := transferlogic.ReadPolicy(ctx, conn, u)
		if err != nil || p.Used.StringFixed(2) != want {
			t.Fatal("wrong daily payment usage", want, err)
		}
	}
	checkUsed("0.01")
	if _, err = service.PayBalance(ctx, actor, token, q.MerchantOrderIdx, "0.01"); err == nil {
		t.Fatal("balance paid during processing")
	}
	if err = deposit.SettleMerchantSol(ctx, tx, ledger, q.QuoteIdx, q.MerchantOrderIdx); !errors.Is(err, deposit.ErrSolNotFinalized) {
		t.Fatal("settled without finality", err)
	}
	var network deposit.SolDepositNetwork = &merchantTestNetwork{Service: chain, failed: failed}
	if live {
		network = &lostDevnetAck{Service: chain}
	}
	worker, err := deposit.NewSolExecution(conn, network, q.QuoteIdx, terms, sponsor)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := worker.Step(ctx)
	if err != nil || signed.ExecutionState != deposit.SolSigned {
		t.Fatal("sign", err)
	}
	t.Logf("merchant=%s quote=%s tx=%s", q.MerchantOrderIdx, q.QuoteIdx, signed.TxSignature.String)
	if _, err = worker.Step(ctx); !errors.Is(err, errLostDevnetAck) {
		t.Fatal("expected lost send acknowledgement", err)
	}
	worker, err = deposit.NewSolExecution(conn, network, q.QuoteIdx, terms, sponsor)
	if err != nil {
		t.Fatal(err)
	}
	for {
		row, err := worker.Step(ctx)
		if row != nil && row.TxSignature.String != signed.TxSignature.String {
			t.Fatal("replaced signed transaction")
		}
		if err == nil && (row.ExecutionState == deposit.SolFinalized || row.ExecutionState == deposit.SolFailed) {
			if failed != (row.ExecutionState == deposit.SolFailed) {
				t.Fatal("unexpected final state", row.ExecutionState)
			}
			t.Logf("slot=%d fee_lamports=%d final_state=%s", row.FinalizedSlot, row.ActualLamportsFee, row.ExecutionState)
			break
		}
		if !live || ctx.Err() != nil {
			t.Fatal("failed to observe original wire", err)
		}
		time.Sleep(2 * time.Second)
	}
	if !live && !failed {
		mustExec(t, db, "ALTER TABLE event_outbox ADD CONSTRAINT test_merchant_sol_event CHECK (kind <> 'merchant.sol_paid')")
		if err = deposit.SettleMerchantSol(ctx, tx, ledger, q.QuoteIdx, q.MerchantOrderIdx); err == nil {
			t.Fatal("committed merchant payment without its event")
		}
		var count int
		if err = db.QueryRow("SELECT (SELECT COUNT(*) FROM ledger_voucher)+(SELECT COUNT(*) FROM merchant_payable)+(SELECT COUNT(*) FROM merchant_order WHERE state='paid')").Scan(&count); err != nil || count != 0 {
			t.Fatal("partial payment", count, err)
		}
		mustExec(t, db, "ALTER TABLE event_outbox DROP CHECK test_merchant_sol_event")
	}
	for range 2 {
		if err = deposit.SettleMerchantSol(ctx, tx, ledger, q.QuoteIdx, q.MerchantOrderIdx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = deposit.CreditSol(ctx, tx, ledger, q.QuoteIdx); err == nil {
		t.Fatal("credited merchant funds to user")
	}
	row, err := service.Checkout(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	details, err := service.CheckoutStatus(ctx, row, actor)
	if err != nil || details.SolTxSignature != signed.TxSignature.String || details.SolNetworkFee != "0.00001" || failed && details.SolAttemptStatus != deposit.SolFailed || !failed && details.PaymentIdx == "" {
		t.Fatal("payer receipt", details, err)
	}
	other, err := service.CheckoutStatus(ctx, row, user.Actor{UserID: 2, AuthVersion: 1})
	if err != nil || other.SolTxSignature != "" || other.PaymentIdx != "" {
		t.Fatal("another payer saw the receipt", err)
	}
	if failed {
		checkUsed("0.00")
	} else {
		checkUsed("0.01")
	}
	var payable string
	var events, entries int
	if err = db.QueryRow("SELECT CAST(COALESCE(SUM(balance_usd),0) AS DECIMAL(20,2)) FROM merchant_payable").Scan(&payable); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT COUNT(*) FROM event_outbox WHERE kind='merchant.sol_paid'").Scan(&events); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT COUNT(*) FROM ledger_entry WHERE account_id IS NOT NULL").Scan(&entries); err != nil {
		t.Fatal(err)
	}
	if entries != 0 || failed && (row.State != bo.OrderOpen || payable != "0.00" || events != 0) || !failed && (row.State != bo.OrderPaid || payable != "0.01" || events != 1 || row.PaidFeeUsd != "0.001") {
		t.Fatal(row.State, payable, entries, events)
	}
}
