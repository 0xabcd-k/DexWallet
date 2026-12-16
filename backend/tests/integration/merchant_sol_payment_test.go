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

const merchantTestUSDT = chainassets.SolanaDevnetTestUSDTPrefix + liveTestUSDTMint

type merchantTestNetwork struct {
	*chainassets.Service
	failed, seen, createdElsewhere bool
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
	if n.failed || n.createdElsewhere {
		funding = 0
	}
	return chainassets.SolDepositObservation{Seen: true, Finalized: true, Failed: n.failed, Slot: 123, Fee: terms.FeeLamports, Funding: funding}, nil
}

func TestMerchantSolSettlement(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failed bool
	}{{"success", false}, {"failure", true}} {
		for _, asset := range []string{chainassets.SolanaDevnetSOL, chainassets.SolanaDevnetUSDC, merchantTestUSDT} {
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

func TestMerchantTestUSDTDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_TEST_USDT_EXECUTE") != "1" {
		t.Skip("requires explicit Devnet project test USDT transfers")
	}
	merchantSolOrder(t, true, false, merchantTestUSDT)
}

func merchantSolOrder(t *testing.T, live, failed bool, asset string) {
	t.Helper()
	rounds := 1
	if _, token := chainassets.SolanaTokenMint(asset); token && !failed {
		rounds = 2
	}
	solUSD := "100"
	if !live && asset == chainassets.SolanaDevnetSOL {
		solUSD = "1800"
	}
	merchantSolFixtureRounds(t, live, failed, asset, "", rounds, solUSD, merchantSolFixture.checkOrder)
}

func withMerchantSolFixture(t *testing.T, live, failed bool, asset, suffix string, check func(merchantSolFixture, *testing.T, context.Context, int)) {
	t.Helper()
	solUSD := "100"
	if !live {
		solUSD = "1800"
	}
	merchantSolFixtureRounds(t, live, failed, asset, suffix, 1, solUSD, check)
}

func merchantSolFixtureRounds(t *testing.T, live, failed bool, asset, suffix string, rounds int, solUSD string, check func(merchantSolFixture, *testing.T, context.Context, int)) {
	t.Helper()
	recipient := "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5"
	var existing atomic.Bool
	mint, isToken := chainassets.SolanaTokenMint(asset)
	if live && isToken {
		if asset == merchantTestUSDT {
			recipient = os.Getenv("DEXWALLET_TEST_MERCHANT_TEST_USDT_RECIPIENT")
		} else {
			recipient = os.Getenv("DEXWALLET_TEST_MERCHANT_USDC_RECIPIENT")
		}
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
			case "getBalance":
				result = map[string]any{"value": uint64(1000000000)}
			case "getBlockHeight":
				result = 100
			case "getLatestBlockhash":
				result = map[string]any{"context": map[string]int{"slot": 1000}, "value": chainassets.SolanaBlock{Blockhash: "F1VvomZpGxaB9taEwSuT1WwAaqP99RYjQXoEkodmvxhA", LastValidBlockHeight: 500}}
			case "getMultipleAccounts":
				tokenAccount := func(owner string) any {
					return map[string]any{"owner": "TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA", "data": map[string]any{"parsed": map[string]any{"type": "account", "info": map[string]any{"owner": owner, "mint": mint, "state": "initialized", "tokenAmount": map[string]any{"amount": "1000000", "decimals": 6}}}}}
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
	// Leave room for the run ID, asset and scenario in MySQL's 64-byte database name.
	resource := "shop_sol_ok"
	if failed {
		resource = "shop_sol_fail"
	}
	if live {
		resource = "shop_sol_live"
	}
	if asset == chainassets.SolanaDevnetUSDC {
		resource += "_usdc"
	} else if asset == merchantTestUSDT {
		resource += "_usdt"
	}
	db, users := userDatabase(t, resource+suffix)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	mustExec(t, db, "INSERT INTO merchant_user(email,password_hash) VALUES('shop@example.test','unused')")
	mustExec(t, db, "INSERT INTO merchant_enterprise(main_account_id) VALUES(1)")
	mustExec(t, db, "INSERT INTO merchant_profile(enterprise_id,state,revision,details_json) VALUES(1,'active',1,'{}')")
	conn, tx := sqlx.NewSqlConnFromDB(db), transaction.New(db)
	ledger := account.New(accounts.NewUserAccountModel(conn))
	client := redis.NewClient(&redis.Options{Addr: testenv.RedisAddress, Password: os.Getenv("DEXWALLET_REDIS_PASSWORD")})
	defer client.Close()
	ns := testRun.Name("redis", resource)
	service, err := newMerchantFixtureService(conn, tx, users, client, ns, ledger, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	now := time.Now().Unix()
	route := &chainassets.SolanaDepositFeeConfig{Recipient: recipient, FeePayer: base58.Encode(sponsor.Public().(ed25519.PublicKey))}
	config := &chainassets.DepositQuoteConfig{Version: "merchant-devnet-fixture", AsOf: now - 20, ValidUntil: now + 300, SolanaSOL: route, SolanaSOLReviewAfter: 10 * time.Minute, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.SolanaDevnetSOL, USDPerCoin: solUSD, EstimatedGas: "0"}}}
	node := chainassets.Endpoint{Network: chainassets.SolanaDevnet, URL: endpoint}
	switch asset {
	case chainassets.SolanaDevnetUSDC:
		config.SolanaUSDC, config.SolanaUSDCReviewAfter = route, 10*time.Minute
		config.Assets = append(config.Assets, chainassets.DepositQuoteRate{AssetID: asset, USDPerCoin: "0.97", EstimatedGas: "0"})
	case merchantTestUSDT:
		node.TestUSDTContract = liveTestUSDTMint
		config.SolanaTestUSDT, config.SolanaTestUSDTReviewAfter = route, 10*time.Minute
		config.Assets = append(config.Assets, chainassets.DepositQuoteRate{AssetID: asset, USDPerCoin: "0.98", EstimatedGas: "0"})
	}
	var limit chainassets.Limiter = wdTestLimiter{}
	if live {
		limit = chainassets.NewRedisLimiter(client, ns, 30)
	}
	chain, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{node}, DepositQuotes: config, Timeout: 20 * time.Second}, limit)
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	if chain.SupportsMerchantSol(chainassets.SolanaDevnetTestUSDTPrefix+chainassets.DevnetUSDCMint) || chain.SupportsMerchantSol(chainassets.SolanaDevnetTestUSDTPrefix+recipient) {
		t.Fatal("unconfigured mint available for merchant payment")
	}
	if id := chain.MerchantTestUSDTAssetID(); (asset == merchantTestUSDT && id != asset) || (asset != merchantTestUSDT && id != "") {
		t.Fatal("wrong merchant test mint", id)
	}
	f := merchantSolFixture{db, service, chain, tx, ledger, users, payer, sponsor, ns, client, asset, live, failed}
	for n := 1; n <= rounds; n++ {
		if !t.Run(fmt.Sprintf("order%d", n), func(t *testing.T) { check(f, t, ctx, n) }) {
			return
		}
		existing.Store(true)
	}
}

func newMerchantFixtureService(conn sqlx.SqlConn, tx *transaction.Runner, users *user.Service, client *redis.Client, ns string, ledger *account.Service, testRefunds bool) (*bo.Service, error) {
	return bo.New(bo.Config{DevnetTestUSDTRefunds: testRefunds, AdminSecret: strings.Repeat("a", 32), MerchantSecret: strings.Repeat("m", 32)}, auth.Config{Secret: strings.Repeat("s", 32)}, conn, tx, users, nil, client, ns, strings.Repeat("i", 32), nil, ledger, true)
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
	f.checkOrderATA(t, ctx, n, n == 1)
}

func (f merchantSolFixture) checkOrderATA(t *testing.T, ctx context.Context, n int, expectCreate bool) {
	t.Helper()
	db, service, chain, tx, ledger := f.db, f.service, f.chain, f.tx, f.ledger
	payer, sponsor, live, failed := f.payer, f.sponsor, f.live, f.failed
	conn := sqlx.NewSqlConnFromDB(db)
	token := fmt.Sprintf("%032x", n)
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) VALUES(1,?,'Shop','Book',0.01,15,'chain,balance',?,'https://example.test','open',TIMESTAMPADD(MINUTE,15,UTC_TIMESTAMP(3)))`, fmt.Sprintf("book-%d", n), token)
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	wallet := base58.Encode(payer.Public().(ed25519.PublicKey))
	legacy, err := service.QuoteSol(ctx, chain, actor, token, wallet, f.asset, false)
	if err != nil || !legacy.FeeFundingPending {
		t.Fatal("old client obtained executable offer", err)
	}
	q, err := service.QuoteSol(ctx, chain, actor, token, wallet, f.asset, true)
	if err != nil {
		t.Fatal(err)
	}
	funded := !live && f.asset == chainassets.SolanaDevnetSOL
	if funded {
		if !q.FeeFundingPending || q.SolFailureFeeCapUSD != "0.01" {
			t.Fatal("insufficient reserve", q.SolFailureFeeCapUSD, err)
		}
		mustExec(t, db, "INSERT INTO user_account(user_id,kind,balance) VALUES(1,'usd_balance',0.01)")
		q, err = service.QuoteSol(ctx, chain, actor, token, wallet, f.asset, true)
	}
	if err != nil || q.FeeFundingPending || (!funded && q.SolFailureFeeCapUSD != "0.00") {
		t.Fatal("funded offer", q.SolFailureFeeCapUSD, err)
	}
	payment, err := q.MerchantSolPayment()
	if err != nil {
		t.Fatal(err)
	}
	terms := payment.Terms
	wantFeeUSD := "0.001"
	if f.asset != chainassets.SolanaDevnetSOL {
		wantAtoms := uint64(11340)
		wantFeeUSD = "0.0009991"
		if f.asset == merchantTestUSDT {
			wantAtoms, wantFeeUSD = 11225, "0.0009996"
		}
		if terms.TokenAtoms != wantAtoms || terms.TokenAssetID != f.asset || terms.GrossLamports != 0 || (terms.MaxFundingLamports > 0) != expectCreate || terms.MaxFundingLamports > 3000000 {
			t.Fatal("unexpected token or storage budget", terms)
		}
	} else if funded {
		wantFeeUSD = "0.018"
		if terms.GrossLamports != 15556 {
			t.Fatal(terms)
		}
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
	if _, err = service.AuthorizeSol(ctx, chain, actor, token, q.QuoteIdx, base58.Encode(ed25519.Sign(payer, []byte("another order"))), q.SolFailureFeeCapUSD); err == nil {
		t.Fatal("accepted signature for another order")
	}
	if _, err = service.AuthorizeSol(ctx, chain, actor, token, q.QuoteIdx, signature, ""); err == nil {
		t.Fatal("missing USD consent accepted")
	}
	if funded {
		mustExec(t, db, "UPDATE user_account SET balance=0 WHERE user_id=1 AND kind='usd_balance'")
		if _, err = service.AuthorizeSol(ctx, chain, actor, token, q.QuoteIdx, signature, q.SolFailureFeeCapUSD); err == nil {
			t.Fatal("reserve disappeared before acceptance")
		}
		var count int
		if err = db.QueryRow("SELECT COUNT(*) FROM sol_deposit_order WHERE quote_idx=?", q.QuoteIdx).Scan(&count); err != nil || count != 0 {
			t.Fatal(count, err)
		}
		mustExec(t, db, "UPDATE user_account SET balance=0.01 WHERE user_id=1 AND kind='usd_balance'")
	}
	for range 2 {
		row, err := service.AuthorizeSol(ctx, chain, actor, token, q.QuoteIdx, signature, q.SolFailureFeeCapUSD)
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
	// An idempotent ATA creation may find an account created after the quote.
	createdElsewhere := !live && !failed && f.asset == merchantTestUSDT && n == 1
	var network deposit.SolDepositNetwork = &merchantTestNetwork{Service: chain, failed: failed, createdElsewhere: createdElsewhere}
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
			if failed || createdElsewhere {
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
		if err = db.QueryRow("SELECT (SELECT COUNT(*) FROM ledger_voucher WHERE business_type<>'sol_gas_fee')+(SELECT COUNT(*) FROM merchant_payable)+(SELECT COUNT(*) FROM merchant_order WHERE state='paid')").Scan(&count); err != nil || count != 0 {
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
	if !failed && f.asset != chainassets.SolanaDevnetSOL {
		wantTotal, wantFee := "0.01134", "0.00103"
		if f.asset == merchantTestUSDT {
			wantTotal, wantFee = "0.011225", "0.00102"
		}
		if details.SolTokenAssetID != f.asset || details.SolPaidToken != wantTotal || details.SolChargedFeeToken != wantFee {
			t.Fatal("payer token receipt", details)
		}
	} else if details.SolTokenAssetID != "" || details.SolPaidToken != "" || details.SolChargedFeeToken != "" {
		t.Fatal("unexpected token charge", details)
	}
	other, err := service.CheckoutStatus(ctx, row, user.Actor{UserID: 2, AuthVersion: 1})
	if err != nil || other.SolTxSignature != "" || other.PaymentIdx != "" || other.SolTokenAssetID != "" || other.SolPaidToken != "" || other.SolChargedFeeToken != "" {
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
	if funded {
		var available, held string
		balances := func(wantAvailable, wantHeld string) {
			if e := db.QueryRow("SELECT CAST(balance AS DECIMAL(20,2)),CAST(held_balance AS DECIMAL(20,2)) FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&available, &held); e != nil || available != wantAvailable || held != wantHeld {
				t.Fatal(available, held, e)
			}
		}
		if failed {
			balances("0.00", "0.01")
			if err = deposit.ResolveSolGas(ctx, tx, ledger, q.QuoteIdx, "wrong", deposit.SolGasOrdinaryFailure, "verified on-chain rejection"); err == nil {
				t.Fatal("unrelated signature settled fee")
			}
			for range 2 {
				if err = deposit.ResolveSolGas(ctx, tx, ledger, q.QuoteIdx, signed.TxSignature.String, deposit.SolGasOrdinaryFailure, "verified on-chain rejection"); err != nil {
					t.Fatal(err)
				}
			}
			balances("0.00", "0.00")
			if err = deposit.ResolveSolGas(ctx, tx, ledger, q.QuoteIdx, signed.TxSignature.String, deposit.SolGasPlatformFault, "different cause"); err == nil {
				t.Fatal("reversed final fee decision")
			}
		} else {
			balances("0.01", "0.00")
		}
	} else if entries != 0 {
		t.Fatal("sub-cent fee created USD ledger entries", entries)
	}
	if failed && (row.State != bo.OrderOpen || payable != "0.00" || events != 0) || !failed && (row.State != bo.OrderPaid || payable != fmt.Sprintf("0.%02d", n) || events != n || row.PaidFeeUsd != wantFeeUSD) {
		t.Fatal(row.State, payable, entries, events)
	}
}
