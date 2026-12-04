//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const tonPayer = "0:a393a594688a53f6138d88f3447a8991093cc387f0463d0acd955289fadbef7a"
const tonSponsor = "0:100769e6dae579cfbc5ca1637c88d6c83a6c2195b3e571f1e35f20b45b2fa4d0"

type tonDepositProof struct {
	Quote                                            chainassets.DepositPreview
	UserSignature, OrderSignature, PlatformSignature string
	Evidence                                         chainassets.TONEvidence
}
type tonLostAck struct {
	*chainassets.Service
	sent bool
}

func (n *tonLostAck) SubmitTON(ctx context.Context, net string, wire []byte) error {
	if n.sent {
		return errors.New("original dispatch was already submitted")
	}
	err := n.Service.SubmitTON(ctx, net, wire)
	if err != nil {
		return err
	}
	n.sent = true
	return errors.New("test dropped TON broadcast acknowledgement")
}

func TestTONNativeSelfDepositLive(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_TON_NATIVE_DEPOSIT_EXECUTE") != "1" {
		t.Skip("requires explicit TON Testnet transfer")
	}
	runTONDepositLive(t, false, false)
}
func TestTONJettonSelfDepositLive(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_TON_JETTON_DEPOSIT_EXECUTE") != "1" {
		t.Skip("requires explicit test USDT transfer")
	}
	runTONDepositLive(t, true, false)
}
func TestTONNativeBeneficiaryDepositLive(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_TON_NATIVE_BENEFICIARY_EXECUTE") != "1" {
		t.Skip("requires explicit test TON transfer for another user")
	}
	runTONDepositLive(t, false, true)
}
func TestTONJettonBeneficiaryDepositLive(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_TON_JETTON_BENEFICIARY_EXECUTE") != "1" {
		t.Skip("requires explicit test Jetton transfer for another user")
	}
	runTONDepositLive(t, true, true)
}
func runTONDepositLive(t *testing.T, token, forOther bool) {
	raw, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_TON_USER_KEYS"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	var source struct{ UserMnemonic []string }
	if err = json.Unmarshal(raw, &source); err != nil {
		t.Fatal(err)
	}
	k, err := wallet.SeedToPrivateKey(source.UserMnemonic, "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(k)
	raw2, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_TON_PLATFORM_PHRASE"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw2)
	sk, err := wallet.SeedToPrivateKey(strings.Fields(string(raw2)), "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(sk)
	label := "ton_native_live"
	if token {
		label = "ton_jetton_live"
	}
	db, users := userDatabase(t, label)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'ton-test'),(2,'beneficiary')")
	rdb := redis.NewClient(&redis.Options{Addr: testenv.RedisAddress, Password: os.Getenv("DEXWALLET_REDIS_PASSWORD")})
	defer rdb.Close()
	ns := testRun.Name("redis", label)
	now := time.Now().Unix()
	route := &chainassets.TONDepositFeeConfig{PlatformWallet: tonSponsor, TonAPIURL: "https://testnet.tonapi.io"}
	asset := "ton-testnet:ton"
	node := chainassets.Endpoint{Network: chainassets.TONTestnet, URL: "https://testnet.toncenter.com"}
	config := &chainassets.DepositQuoteConfig{TONNativeBeneficiary: forOther && !token, TONNativeExecution: !token, TONNative: route, Version: "w5-self-test", Assets: []chainassets.DepositQuoteRate{{AssetID: asset, USDPerCoin: "100", EstimatedGas: "0.001"}}, AsOf: now - 60, ValidUntil: now + 3600}
	b := deposit.TonBudget{Sender: tonPayer, Recipient: tonSponsor, MaxGrossNano: 13_000_000, MaxFeeNano: 3_000_000}
	limit := b.MaxGrossNano
	if forOther && !token {
		config.Assets[0].USDPerCoin = "200" // Keep the gross transfer within the existing 0.013 TON test budget.
	}
	if token {
		asset = chainassets.TONDepositTestUSDT
		node.TestUSDTContract = chainassets.TONDepositTestMaster
		config.TONNative = nil
		config.TONTestUSDT = route
		config.TONTestUSDTExecution = true
		config.TONTestUSDTBeneficiary = forOther
		config.Assets[0].USDPerCoin = "200"
		config.Assets = append(config.Assets, chainassets.DepositQuoteRate{AssetID: asset, USDPerCoin: "98", EstimatedGas: "0.004"})
		b.MaxGrossNano = 0
		b.MaxJettonAtoms = 25_000
		b.MaxFeeNano = 6_000_000
		limit = b.MaxJettonAtoms
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{node}, DepositQuotes: config}, chainassets.NewRedisLimiter(rdb, ns, 30))
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	conn := sqlx.NewSqlConnFromDB(db)
	runner := transaction.New(db)
	ledger := account.New(accounts.NewUserAccountModel(conn))
	quotes := deposit.NewConfirmations(conn, rdb, ns)
	orders := deposit.NewTonOrders(conn, quotes, users, runner, chain, ledger)
	ctx := context.Background()
	creditUser := int64(1)
	var q chainassets.DepositPreview
	if forOther {
		creditUser = 2
		q, err = chain.PreviewBeneficiaryDeposit(ctx, 1, chainassets.DepositBeneficiary{UserID: creditUser, Idx: "01234567890123456"}, asset, "2.00", tonPayer)
	} else {
		q, err = chain.PreviewWalletDeposit(ctx, 1, asset, "1.00", tonPayer)
	}
	if err != nil {
		t.Fatal("preview", err, errors.Unwrap(err))
	}
	if err = deposit.OfferTONReserve(ctx, ledger, 1, &q); err != nil || !q.FeeFundingPending {
		t.Fatal("expected insufficient payer USD", err)
	}
	mustExec(t, db, "INSERT INTO user_account(user_id,kind,balance) VALUES(1,'usd_balance',3)")
	if err = deposit.OfferTONReserve(ctx, ledger, 1, &q); err != nil || q.FeeFundingPending {
		t.Fatal("expected funded offer", err)
	}
	q, err = quotes.Offer(ctx, 1, q)
	if err != nil {
		t.Fatal(err)
	}
	if q.FeeFundingPending {
		t.Fatal("missing funded TON offer")
	}
	if _, err = quotes.Confirm(ctx, 1, q.QuoteIdx); err != nil {
		t.Fatal(err)
	}
	r, err := q.TONRelay(nil, nil)
	if err != nil || r.Atoms.Int64() > limit || r.Recipient != b.Recipient || r.Sender != b.Sender || r.W5AdvanceNano == 0 || r.W5AdvanceNano >= chainassets.TONDepositAttachmentNano {
		t.Fatal("unexpected test transfer", err)
	}
	sig := ed25519.Sign(k, r.UserDigest)
	digest := q.TONOrderDigest()
	proof := tonDepositProof{Quote: q, UserSignature: hex.EncodeToString(sig), OrderSignature: hex.EncodeToString(ed25519.Sign(k, digest[:]))}
	accepted, err := orders.Authorize(ctx, user.Actor{UserID: 1, AuthVersion: 1}, q.QuoteIdx, proof.UserSignature, proof.OrderSignature, q.TONFailureFeeCapUSD)
	if err != nil || !accepted.FailureFeeHoldId.Valid || accepted.FailureFeeCapUsd.Decimal.StringFixed(2) != q.TONFailureFeeCapUSD || accepted.State != deposit.Accepted || accepted.AssetID != asset || accepted.BeneficiaryIdx != q.Beneficiary.PublicIdx() {
		t.Fatal("admit", err)
	}
	o := accepted.TonDepositOrder
	lost := &tonLostAck{Service: chain}
	worker := deposit.NewTonExecution(conn, runner, ledger, lost)
	for attempt := 0; attempt < 6; attempt++ {
		o, err = worker.Step(ctx, q.QuoteIdx, b, sk)
		if err == nil || !strings.Contains(err.Error(), "429") {
			break
		}
		time.Sleep(4 * time.Second)
	}
	if err != nil || o.State != deposit.TonSigned {
		t.Fatal("platform signature", err)
	}
	proof.PlatformSignature = o.PlatformSignature.String
	save := func() {
		if path := os.Getenv("DEXWALLET_TEST_TON_PUBLIC_PROOF"); path != "" {
			data, e := json.MarshalIndent(proof, "", "  ")
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(path, append(data, '\n'), 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	save()
	t.Logf("signed quote=%s dispatch=%s gross=%s fee_cap=%s", q.QuoteIdx, o.DispatchHash.String, q.PayQuantity, q.MaxGas)
	for deadline := time.Now().Add(6 * time.Minute); time.Now().Before(deadline); {
		o, err = worker.Step(ctx, q.QuoteIdx, deposit.TonBudget{}, nil)
		if lost.sent {
			worker = deposit.NewTonExecution(conn, runner, ledger, chain)
		}
		if err != nil {
			t.Log("observation", err)
			time.Sleep(4 * time.Second)
			continue
		}
		if o.FailureFeeOutcome == "not_executed" {
			if lost.sent || o.FeeBroadcastAt.Valid || !o.FailureFeeChargedUsd.Valid || !o.FailureFeeChargedUsd.Decimal.IsZero() {
				t.Fatal("incorrect unsent settlement", o.FailureFeeOutcome)
			}
			var a, h decimal.Decimal
			if e := db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&a, &h); e != nil || !a.Equal(decimal.NewFromInt(3)) || !h.IsZero() {
				t.Fatal("unsent reserve not released", e, a, h)
			}
			t.Logf("original order requires a new quote: no broadcast, full USD reserve returned, quote=%s", q.QuoteIdx)
			if forOther && token {
				return
			}
			t.Fatal("expected successful test transfer")
		}
		if o.State == deposit.TonCredited || o.State == deposit.TonReview {
			for tries := 0; tries < 5; tries++ {
				if token {
					ps, _ := hex.DecodeString(proof.PlatformSignature)
					relay, e := q.TONRelay(sig, ps)
					if e != nil {
						t.Fatal(e)
					}
					proof.Evidence, err = chain.ReadTONJettonDepositEvidence(ctx, relay)
				} else {
					proof.Evidence, err = chain.ReadTONDepositEvidence(ctx, o.DispatchHash.String)
				}
				if err == nil && len(proof.Evidence.Block) > 0 {
					break
				}
				time.Sleep(4 * time.Second)
			}
			if err != nil || len(proof.Evidence.Block) == 0 {
				t.Fatal("final proof", err)
			}
			save()
			if o.State != deposit.TonCredited || o.FailureFeeOutcome != "covered_on_chain" || !o.FailureFeeChargedUsd.Valid || !o.FailureFeeChargedUsd.Decimal.IsZero() || !o.ReceiveHash.Valid || !o.CreditVoucherId.Valid {
				t.Fatal("final review", o.ActualFeeNano, o.ReceiveHash)
			}
			if !lost.sent {
				t.Fatal("missing simulated lost acknowledgement")
			}
			again, e := worker.Step(ctx, q.QuoteIdx, deposit.TonBudget{}, nil)
			if e != nil || again.CreditVoucherId != o.CreditVoucherId {
				t.Fatal("replay", e)
			}
			if forOther {
				var payerBalance, payerHeld decimal.Decimal
				if e := db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&payerBalance, &payerHeld); e != nil || !payerBalance.Equal(decimal.NewFromInt(3)) || !payerHeld.IsZero() {
					t.Fatal("payer reserve was not returned", e)
				}
				rows, _, e := orders.BeneficiaryPayments(ctx, 1, "", token)
				if e != nil || len(rows) != 1 || rows[0].QuoteIdx != q.QuoteIdx || rows[0].BeneficiaryIdx != q.Beneficiary.Idx || rows[0].AssetID != asset {
					t.Fatal("payer history", e)
				}
			}
			page, e := ledger.Entries(ctx, creditUser, accounts.KindUSD, 0, 10)
			if e != nil {
				t.Fatal(e)
			}
			var credits int
			for _, entry := range page.Entries {
				if entry.DepositOrderIdx == q.QuoteIdx {
					credits++
				}
			}
			if credits != 1 || o.CreditedUsd.Decimal.LessThan(decimal.RequireFromString(q.NetUSD)) {
				t.Fatal("credited amount or statement", credits, o.CreditedUsd)
			}
			storedSig, e := hex.DecodeString(o.PlatformSignature.String)
			if e != nil {
				t.Fatal(e)
			}
			relay, e := q.TONRelay(sig, storedSig)
			if e != nil {
				t.Fatal(e)
			}
			var receipt chainreceipt.Receipt
			var total *big.Int
			if token {
				var costs *chainreceipt.TONJettonCosts
				receipt, total, costs, e = chainreceipt.VerifyTONJettonDeposit(proof.Evidence, relay)
				if e == nil && (costs.Excess != o.JettonExcessNano.Int64 || costs.Reserve != o.JettonReserveNano.Int64 || costs.Surplus != o.RelaySurplusNano.Int64 || !o.JettonSenderFeeNano.Valid || costs.SenderPaid != o.JettonSenderFeeNano.Int64 || receipt.Event.Atoms != r.Atoms.String()) {
					t.Fatal("Jetton funds differ from order", costs)
				}
			} else {
				receipt, total, e = chainreceipt.VerifyTONDeposit(proof.Evidence, relay)
			}
			if e != nil || total.Int64() != o.ActualFeeNano.Int64 {
				t.Fatal("receipt replay", e)
			}
			t.Logf("credited receive=%s masterchain=%d fee_nano=%d usd=%s", o.ReceiveHash.String, receipt.Transaction.Slot, o.ActualFeeNano.Int64, o.CreditedUsd.Decimal.StringFixed(2))
			return
		}
		time.Sleep(4 * time.Second)
	}
	t.Fatal("no final TON receipt", q.QuoteIdx)
}
