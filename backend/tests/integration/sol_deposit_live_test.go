//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const liveTestUSDTMint = "2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5"

type liveDepositToken struct {
	assetID, recipientEnv, usdRate, resource string
	atoms                                    uint64
}

// Explicit live test using only the user key of the funded disposable Devnet fixture.
func TestSolanaDevnetDepositAuthorization(t *testing.T) {
	liveSolOrder(t, false, nil, 0, false)
}

func TestSolanaDevnetDepositExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_SOL_EXECUTE") != "1" {
		t.Skip("explicit one-order Devnet SOL transfer only")
	}
	liveSolOrder(t, true, nil, 0, false)
}

func TestSolanaDevnetBeneficiaryDepositExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_SOL_BENEFICIARY_EXECUTE") != "1" {
		t.Skip("explicit one-order Devnet SOL transfer for another user only")
	}
	liveSolOrder(t, true, nil, 0, true)
}

// Two independent orders use the same dedicated recipient. Only the first may fund its ATA.
func TestSolanaDevnetUSDCDepositExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_USDC_EXECUTE") != "1" {
		t.Skip("explicit two-order Devnet USDC transfer only")
	}
	liveTokenOrders(t, false, liveDepositToken{chainassets.SolanaDevnetUSDC, "DEXWALLET_TEST_USDC_RECIPIENT", "1", "usdc", 11000})
}

func TestSolanaDevnetTestUSDTDepositExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_USDT_EXECUTE") != "1" {
		t.Skip("explicit two-order Devnet test USDT transfer only")
	}
	liveTokenOrders(t, false, liveDepositToken{chainassets.SolanaDevnetTestUSDTPrefix + liveTestUSDTMint, "DEXWALLET_TEST_USDT_RECIPIENT", "0.98", "test_usdt", 11225})
}

func TestSolanaDevnetUSDCBeneficiaryDepositExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_USDC_BENEFICIARY_EXECUTE") != "1" {
		t.Skip("explicit two-order Devnet USDC transfer for another user only")
	}
	liveTokenOrders(t, true, liveDepositToken{chainassets.SolanaDevnetUSDC, "DEXWALLET_TEST_USDC_RECIPIENT", "2", "usdc_beneficiary", 10000})
}

func TestSolanaDevnetTestUSDTBeneficiaryDepositExecution(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_USDT_BENEFICIARY_EXECUTE") != "1" {
		t.Skip("explicit two-order Devnet test USDT transfer for another user only")
	}
	liveTokenOrders(t, true, liveDepositToken{chainassets.SolanaDevnetTestUSDTPrefix + liveTestUSDTMint, "DEXWALLET_TEST_USDT_RECIPIENT", "1.96", "usdt_beneficiary", 10204})
}

func liveTokenOrders(t *testing.T, forOther bool, token liveDepositToken) {
	t.Helper()
	if !t.Run("create", func(t *testing.T) { liveSolOrder(t, true, &token, 1488440, forOther) }) {
		return
	}
	t.Run("existing", func(t *testing.T) { liveSolOrder(t, true, &token, 0, forOther) })
}

func liveSolOrder(t *testing.T, execute bool, token *liveDepositToken, funding int64, forOther bool) {
	t.Helper()
	keyFile := os.Getenv("DEXWALLET_TEST_SOL_USER_KEY_FILE")
	if keyFile == "" {
		if execute {
			t.Fatal("explicit execution requires Devnet user key")
		}
		t.Skip("set the dedicated Devnet user key file to run the live simulation")
	}
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	var sk ed25519.PrivateKey
	if json.Unmarshal(raw, &sk) != nil || len(sk) != ed25519.PrivateKeySize {
		t.Fatal("expected a Devnet CLI user keypair")
	}
	defer clear(sk)
	const wallet = "9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf"
	if base58.Encode(sk.Public().(ed25519.PublicKey)) != wallet {
		t.Fatal("wrong Devnet test user")
	}
	endpoint := os.Getenv("DEXWALLET_TEST_SOL_RPC")
	if endpoint == "" {
		endpoint = "https://api.devnet.solana.com"
	}
	resource := "sol_deposit_auth"
	if execute {
		resource = "sol_deposit_exec"
	}
	if forOther {
		resource = "sol_for_other"
	}
	if token != nil {
		resource = token.resource + "_existing"
		if funding > 0 {
			resource = token.resource + "_new"
		}
	}
	db, users := userDatabase(t, resource)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'devnet')")
	client := redis.NewClient(&redis.Options{Addr: testenv.RedisAddress, Password: os.Getenv("DEXWALLET_REDIS_PASSWORD")})
	defer client.Close()
	ns := testRun.Name("redis", resource)
	now := time.Now().Unix()
	assetID := "solana-devnet:sol"
	route := &chainassets.SolanaDepositFeeConfig{FeePayer: "DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN", Recipient: "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5"}
	config := &chainassets.DepositQuoteConfig{SolanaSOLBeneficiary: forOther && token == nil, SolanaSOLReviewAfter: 10 * time.Minute, Version: "devnet-auth-test", AsOf: now - 60, ValidUntil: now + 300, SolanaSOL: route, Assets: []chainassets.DepositQuoteRate{{AssetID: assetID, USDPerCoin: "100", EstimatedGas: "0"}}}
	terms := chainassets.SolDepositTerms{Recipient: route.Recipient, GrossLamports: 110000, FeeLamports: 10000}
	// With a two-cent gross budget keep the isolated transfers within their
	// historical on-chain amounts and credit one cent after the network fee.
	if forOther && token == nil {
		config.Assets[0].USDPerCoin = "200"
		terms.GrossLamports = 100000
	}
	network := chainassets.Endpoint{Network: chainassets.SolanaDevnet, URL: endpoint}
	if token != nil {
		recipient := os.Getenv(token.recipientEnv)
		if recipient == "" {
			t.Fatal("dedicated token collection wallet required")
		}
		assetID = token.assetID
		collection := &chainassets.SolanaDepositFeeConfig{FeePayer: route.FeePayer, Recipient: recipient}
		if assetID == chainassets.SolanaDevnetUSDC {
			config.SolanaUSDC, config.SolanaUSDCReviewAfter = collection, 10*time.Minute
			config.SolanaUSDCBeneficiary = forOther
		} else {
			config.SolanaTestUSDT, config.SolanaTestUSDTReviewAfter = collection, 10*time.Minute
			config.SolanaTestUSDTBeneficiary = forOther
			network.TestUSDTContract = liveTestUSDTMint
		}
		config.Assets = append(config.Assets, chainassets.DepositQuoteRate{AssetID: assetID, USDPerCoin: token.usdRate, EstimatedGas: "0"})
		terms = chainassets.SolDepositTerms{Recipient: recipient, TokenAssetID: assetID, TokenAtoms: token.atoms, FeeLamports: 10000, MaxFundingLamports: funding}
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 20 * time.Second, Networks: []chainassets.Endpoint{network}, DepositQuotes: config}, chainassets.NewRedisLimiter(client, ns, 30))
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	conn := sqlx.NewSqlConnFromDB(db)
	quotes := deposit.NewConfirmations(conn, client, ns)
	orders := deposit.NewSolOrders(conn, quotes, users, transaction.New(db), chain, account.New(accounts.NewUserAccountModel(conn)))
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	ctx := context.Background()
	creditUser := actor.UserID
	var q chainassets.DepositPreview
	if forOther {
		mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(2,'beneficiary')")
		creditUser = 2
		q, err = chain.PreviewBeneficiaryDeposit(ctx, actor.UserID, chainassets.DepositBeneficiary{UserID: creditUser, Idx: devnetBeneficiaryUserIdx}, assetID, "0.02", wallet)
	} else {
		q, err = chain.PreviewWalletDeposit(ctx, actor.UserID, assetID, "0.01", wallet)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := deposit.OfferSolGasReserve(ctx, account.New(accounts.NewUserAccountModel(conn)), actor.UserID, &q); err != nil {
		t.Fatal(err)
	}
	q, err = quotes.Offer(ctx, actor.UserID, q)
	if err != nil {
		t.Fatal(err)
	}
	if q.FeeFundingPending {
		t.Skip("read-only fee preview verified; live sponsored deposit awaits an authorized fee source")
	}
	if _, err = quotes.Confirm(ctx, actor.UserID, q.QuoteIdx); err != nil {
		t.Fatal(err)
	}
	o, err := orders.Prepare(ctx, actor, q.QuoteIdx)
	if err != nil {
		t.Fatal(err)
	}
	if o.AcceptedAt.Valid || o.UserSignature != "" {
		t.Fatal("unauthorized result on prepare")
	}
	msg, err := base64.StdEncoding.DecodeString(o.MessageBase64)
	if err != nil {
		t.Fatal(err)
	}
	signature := base58.Encode(ed25519.Sign(sk, msg))
	accepted, err := orders.Authorize(ctx, actor, q.QuoteIdx, signature, q.SolFailureFeeCapUSD)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := orders.Authorize(ctx, actor, q.QuoteIdx, signature, q.SolFailureFeeCapUSD)
	if err != nil || !accepted.AcceptedAt.Valid || accepted.AcceptedAt != replay.AcceptedAt {
		t.Fatal("acceptance recovery failed", err)
	}
	t.Logf("Devnet order %s message %s: gross %s %s, fee cap %s SOL, accepted %s, quote expiry %s, last valid height %d", o.OrderIdx, o.MessageSha256, q.PayQuantity, assetID, q.MaxGas, accepted.AcceptedAt.Time.UTC().Format(time.RFC3339Nano), time.UnixMilli(q.ExpiresAt).UTC().Format(time.RFC3339Nano), o.LastValidHeight)

	if !execute {
		return
	}
	sponsorRaw, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_SOL_SPONSOR_KEY_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(sponsorRaw)
	var sponsor ed25519.PrivateKey
	if err = json.Unmarshal(sponsorRaw, &sponsor); err != nil || len(sponsor) != ed25519.PrivateKeySize || base58.Encode(sponsor.Public().(ed25519.PublicKey)) != q.FeePayer {
		t.Fatal("wrong dedicated Devnet sponsor")
	}
	defer clear(sponsor)
	lost := &lostDevnetAck{Service: chain}
	worker := func() *deposit.SolExecution {
		w, err := deposit.NewSolExecution(conn, lost, q.QuoteIdx, terms, sponsor)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	exec := worker()
	signed, err := exec.Step(ctx)
	if err != nil || signed.ExecutionState != deposit.SolSigned || !signed.TxSignature.Valid || lost.wire != nil {
		t.Fatal("persist before broadcast", err)
	}
	id := signed.TxSignature.String
	t.Logf("order=%s quote=%s Devnet tx=%s", o.OrderIdx, q.QuoteIdx, id)
	_, err = exec.Step(ctx)
	if !errors.Is(err, errLostDevnetAck) {
		t.Fatal("expected simulated loss after successful RPC submission", err)
	}
	exec = worker() // new executor owns no previous in-memory signing/submission state
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(3 * time.Second)
		result, err := exec.Step(ctx)
		if err != nil {
			t.Log("observing original tx", err)
			continue
		}
		if result.TxSignature.String != id || result.ExecutionState == deposit.SolFailed {
			t.Fatal("unexpected execution result", result.ExecutionState)
		}
		if result.ExecutionState != deposit.SolFinalized {
			continue
		}
		again, err := worker().Step(ctx)
		if err != nil || again.TxSignature.String != id || again.FinalizedSlot != result.FinalizedSlot || again.ActualLamportsFee != terms.FeeLamports {
			t.Fatal("finalized replay", err)
		}
		seen, err := orders.Get(ctx, actor.UserID, q.QuoteIdx)
		if err != nil || seen.ExecutionState != deposit.SolFinalized || seen.TxSignature.String != id {
			t.Fatal("owner cannot recover chain result", err)
		}
		if again.ActualFundingLamports != funding {
			t.Fatal("unexpected storage funding", again.ActualFundingLamports)
		}
		ledger := account.New(accounts.NewUserAccountModel(conn))
		for range 2 {
			credited, err := deposit.CreditSol(ctx, transaction.New(db), ledger, q.QuoteIdx, devnetBeneficiaryIdx)
			if err != nil || !credited.CreditVoucherId.Valid || credited.CreditedUsd.Decimal.StringFixed(2) != "0.01" {
				t.Fatal("USD settlement", err)
			}
		}
		if forOther {
			payer, err := ledger.Entries(ctx, actor.UserID, accounts.KindUSD, 0, 2)
			if err != nil || len(payer.Entries) != 0 {
				t.Fatal("payer received a USD entry", err)
			}
			records, _, err := orders.BeneficiaryPayments(ctx, actor.UserID, "", true, true)
			if err != nil || len(records) != 1 || records[0].AssetID != assetID || records[0].PayQuantity != q.PayQuantity || records[0].QuoteIdx != q.QuoteIdx || records[0].BeneficiaryIdx != q.Beneficiary.Idx {
				t.Fatal("payer history", err)
			}
			legacy, _, err := orders.BeneficiaryPayments(ctx, actor.UserID, "", false, false)
			if err != nil || (token != nil && len(legacy) != 0) || (token == nil && len(legacy) != 1) {
				t.Fatal("SOL-only payer history", err)
			}
			issuer, _, err := orders.BeneficiaryPayments(ctx, actor.UserID, "", true, false)
			wantIssuer := 0
			if token == nil || assetID == chainassets.SolanaDevnetUSDC {
				wantIssuer = 1
			}
			if err != nil || len(issuer) != wantIssuer {
				t.Fatal("SOL and USDC payer history", err)
			}
		}
		entries, err := ledger.Entries(ctx, creditUser, accounts.KindUSD, 0, 2)
		if err != nil || len(entries.Entries) != 1 || entries.Entries[0].DepositOrderIdx != o.OrderIdx || entries.Entries[0].BalanceAfter.StringFixed(2) != "0.01" {
			t.Fatal("owner statement", err)
		}
		t.Logf("order=%s tx=%s finalized_slot=%d asset=%s gross=%s fee_lamports=%d funding_lamports=%d credited_usd=0.01 entries=1 submissions_of_same_wire=%d", o.OrderIdx, id, again.FinalizedSlot, assetID, q.PayQuantity, again.ActualLamportsFee, again.ActualFundingLamports, lost.sent)
		return
	}
	t.Fatalf("Devnet observation deadline for original tx %s", id)
}

var errLostDevnetAck = errors.New("injected lost Devnet send acknowledgement")

type lostDevnetAck struct {
	*chainassets.Service
	wire []byte
	sent int
}

func (n *lostDevnetAck) SubmitSolDeposit(ctx context.Context, wire []byte) error {
	if n.wire != nil && !bytes.Equal(wire, n.wire) {
		return errors.New("attempted replacement transaction")
	}
	if err := n.Service.SubmitSolDeposit(ctx, wire); err != nil {
		return err
	}
	n.sent++
	if n.wire == nil {
		n.wire = bytes.Clone(wire)
		return errLostDevnetAck
	}
	return nil
}
