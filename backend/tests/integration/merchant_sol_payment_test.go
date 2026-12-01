//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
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
func (n *merchantTestNetwork) ObserveSolDeposit(_ context.Context, _ []byte, terms chainassets.SolDepositTerms) (chainassets.SolDepositObservation, error) {
	if !n.seen {
		return chainassets.SolDepositObservation{}, nil
	}
	funding := terms.MaxFundingLamports
	if n.failed {
		funding = 0
	}
	return chainassets.SolDepositObservation{Seen: true, Finalized: true, Failed: n.failed, Slot: 123, Fee: terms.FeeLamports, Funding: funding}, nil
}

func TestMerchantSolSettlement(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failed bool
	}{{"success", false}, {"failure", true}} {
		for _, asset := range []string{chainassets.SolanaDevnetSOL, chainassets.SolanaDevnetUSDC} {
			t.Run(tc.name+"/"+asset, func(t *testing.T) { merchantSolOrder(t, false, tc.failed, asset) })
		}
	}
}
func TestMerchantSolDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_SOL_EXECUTE") != "1" {
		t.Skip("requires explicit testnet merchant transfer")
	}
	merchantSolOrder(t, true, false, chainassets.SolanaDevnetSOL)
}

func TestMerchantUSDCDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_USDC_EXECUTE") != "1" {
		t.Skip("requires explicit Devnet USDC transfers")
	}
	merchantSolOrder(t, true, false, chainassets.SolanaDevnetUSDC)
}

func merchantSolOrder(t *testing.T, live, failed bool, asset string) {
	t.Helper()
	recipient := "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5"
	var existing atomic.Bool
	if live && asset == chainassets.SolanaDevnetUSDC {
		recipient = os.Getenv("DEXWALLET_TEST_MERCHANT_USDC_RECIPIENT")
		if recipient == "" {
			t.Fatal("set a dedicated new Devnet merchant collection wallet")
		}
	}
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
			case "getMultipleAccounts":
				tokenAccount := func(owner string) any {
					return map[string]any{"owner": "TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA", "data": map[string]any{"parsed": map[string]any{"type": "account", "info": map[string]any{"owner": owner, "mint": chainassets.DevnetUSDCMint, "state": "initialized", "tokenAmount": map[string]any{"amount": "1000000", "decimals": 6}}}}}
				}
				var dest any
				if existing.Load() {
					dest = tokenAccount(recipient)
				}
				result = map[string]any{"context": map[string]int{"slot": 100}, "value": []any{tokenAccount(base58.Encode(payer.Public().(ed25519.PublicKey))), dest}}
			case "getMinimumBalanceForRentExemption":
				result = 754475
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
	if asset == chainassets.SolanaDevnetUSDC {
		resource += "_usdc"
	}
	db, users := userDatabase(t, resource)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	mustExec(t, db, "INSERT INTO merchant_user(email,password_hash) VALUES('shop@example.test','unused')")
	mustExec(t, db, "INSERT INTO merchant_enterprise(main_account_id) VALUES(1)")
	mustExec(t, db, "INSERT INTO merchant_profile(enterprise_id,state,revision,details_json) VALUES(1,'active',1,'{}')")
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
	if asset == chainassets.SolanaDevnetUSDC {
		config.SolanaUSDC, config.SolanaUSDCReviewAfter = route, 10*time.Minute
		config.Assets = append(config.Assets, chainassets.DepositQuoteRate{AssetID: asset, USDPerCoin: "0.97", EstimatedGas: "0"})
	}
	var limit chainassets.Limiter = wdTestLimiter{}
	if live {
		limit = chainassets.NewRedisLimiter(client, ns, 30)
	}
	chain, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: endpoint}}, DepositQuotes: config, Timeout: 20 * time.Second}, limit)
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	f := merchantSolFixture{db, service, chain, tx, ledger, users, payer, sponsor, ns, client, asset, live, failed}
	rounds := 1
	if asset == chainassets.SolanaDevnetUSDC && !failed {
		rounds = 2
	}
	for n := 1; n <= rounds; n++ {
		if !t.Run(fmt.Sprintf("order%d", n), func(t *testing.T) { f.checkOrder(t, ctx, n) }) {
			return
		}
		existing.Store(true)
	}
}

type merchantSolFixture struct {
	db             *sql.DB
	service        *bo.Service
	chain          *chainassets.Service
	tx             *transaction.Runner
	ledger         *account.Service
	users          *user.Service
	payer, sponsor ed25519.PrivateKey
	ns             string
	client         *redis.Client
	asset          string
	live, failed   bool
}

func (f merchantSolFixture) checkOrder(t *testing.T, ctx context.Context, n int) {
	t.Helper()
	db, service, chain, tx, ledger := f.db, f.service, f.chain, f.tx, f.ledger
	payer, sponsor, live, failed := f.payer, f.sponsor, f.live, f.failed
	conn := sqlx.NewSqlConnFromDB(db)
	token := fmt.Sprintf("%032x", n)
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) VALUES(1,?,'Shop','Book',0.01,15,'chain,balance',?,'https://example.test','open',TIMESTAMPADD(MINUTE,15,UTC_TIMESTAMP(3)))`, fmt.Sprintf("book-%d", n), token)
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	q, err := service.QuoteSol(ctx, chain, actor, token, base58.Encode(payer.Public().(ed25519.PublicKey)), f.asset)
	if err != nil {
		t.Fatal(err)
	}
	payment, err := q.MerchantSolPayment()
	if err != nil {
		t.Fatal(err)
	}
	terms := payment.Terms
	wantFeeUSD := "0.001"
	if f.asset == chainassets.SolanaDevnetUSDC {
		if terms.TokenAtoms != 11340 || terms.TokenAssetID != f.asset || terms.GrossLamports != 0 || (terms.MaxFundingLamports > 0) != (n == 1) || terms.MaxFundingLamports > 3000000 {
			t.Fatal("unexpected token or storage budget", terms)
		}
		wantFeeUSD = "0.0009991"
	} else if terms.GrossLamports != 110000 {
		t.Fatal("unexpected SOL budget", terms)
	}
	if terms.FeeLamports != 10000 {
		t.Fatal("unexpected Devnet fee", terms)
	}
	msg, err := base64.StdEncoding.DecodeString(q.SolMessage)
	if err != nil {
		t.Fatal(err)
	}
	signature := base58.Encode(ed25519.Sign(payer, msg))
	if _, err = deposit.NewConfirmations(conn, f.client, f.ns).Get(ctx, 1, q.QuoteIdx); err == nil {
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
		u, err := f.users.FindUserByID(ctx, actor.UserID)
		if err != nil {
			t.Fatal(err)
		}
		p, _, err := transferlogic.ReadPolicy(ctx, conn, u)
		if err != nil || p.Used.StringFixed(2) != want {
			t.Fatal("wrong daily payment usage", want, err)
		}
	}
	checkUsed(fmt.Sprintf("0.%02d", n))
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
	t.Logf("merchant=%s quote=%s tx=%s quantity=%s message_sha256=%s", q.MerchantOrderIdx, q.QuoteIdx, signed.TxSignature.String, q.PayQuantity, q.MessageSHA256)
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
			wantFunding := terms.MaxFundingLamports
			if failed {
				wantFunding = 0
			}
			if row.ActualFundingLamports != wantFunding {
				t.Fatal("wrong actual platform funding", row.ActualFundingLamports, wantFunding)
			}
			t.Logf("slot=%d fee_lamports=%d funding_lamports=%d final_state=%s", row.FinalizedSlot, row.ActualLamportsFee, row.ActualFundingLamports, row.ExecutionState)
			break
		}
		if !live || ctx.Err() != nil {
			t.Fatal("failed to observe original wire", err)
		}
		time.Sleep(2 * time.Second)
	}
	if !live && !failed && n == 1 {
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
	if !failed && f.asset == chainassets.SolanaDevnetUSDC {
		if details.SolPaidUSDC != "0.01134" || details.SolChargedFeeUSDC != "0.00103" {
			t.Fatal("payer USDC receipt", details)
		}
	} else if details.SolPaidUSDC != "" || details.SolChargedFeeUSDC != "" {
		t.Fatal("unexpected USDC charge", details)
	}
	other, err := service.CheckoutStatus(ctx, row, user.Actor{UserID: 2, AuthVersion: 1})
	if err != nil || other.SolTxSignature != "" || other.PaymentIdx != "" || other.SolPaidUSDC != "" || other.SolChargedFeeUSDC != "" {
		t.Fatal("another payer saw the receipt", err)
	}
	if failed {
		checkUsed("0.00")
	} else {
		checkUsed(fmt.Sprintf("0.%02d", n))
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
	if entries != 0 || failed && (row.State != bo.OrderOpen || payable != "0.00" || events != 0) || !failed && (row.State != bo.OrderPaid || payable != fmt.Sprintf("0.%02d", n) || events != n || row.PaidFeeUsd != wantFeeUSD) {
		t.Fatal(row.State, payable, entries, events)
	}
}
