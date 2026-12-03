//go:build integration

package integration

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type lostBaseDepositAck struct {
	*chainassets.Service
	sent int
}

var errLostBaseDepositAck = errors.New("lost Base broadcast response")

func (n *lostBaseDepositAck) BroadcastCheckedBase(ctx context.Context, tx *types.Transaction, q chainassets.DepositPreview, sig string, admit func() error) error {
	if err := n.Service.BroadcastCheckedBase(ctx, tx, q, sig, admit); err != nil {
		return err
	}
	n.sent++
	return errLostBaseDepositAck
}

func TestBaseSepoliaUSDCDepositLive(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_BASE_DEPOSIT_EXECUTE") != "1" {
		t.Skip("explicit dedicated Base Sepolia keys and one test transfer required")
	}
	runBaseDepositLive(t, baseusdc.AssetID, false, false)
}

func TestBaseSepoliaETHDepositLive(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_BASE_ETH_DEPOSIT_EXECUTE") != "1" {
		t.Skip("explicit Base Sepolia ETH deposit required")
	}
	runBaseDepositLive(t, chainassets.BaseSepoliaETH, false, false)
}

func TestBaseSepoliaUSDCBeneficiaryDepositLive(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_BASE_USDC_BENEFICIARY_EXECUTE") != "1" {
		t.Skip("explicit dedicated Base Sepolia USDC beneficiary test transfer required")
	}
	runBaseDepositLive(t, baseusdc.AssetID, true, false)
}

func TestBaseSepoliaETHBeneficiaryDepositLive(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_BASE_ETH_BENEFICIARY_EXECUTE") != "1" {
		t.Skip("explicit dedicated Base Sepolia ETH beneficiary transfer required")
	}
	runBaseDepositLive(t, chainassets.BaseSepoliaETH, true, false)
}

func TestLiveBaseDepositReserveAdmission(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_BASE_RESERVE_ADMISSION") != "1" {
		t.Skip("explicit Base Sepolia simulation and isolated order admission")
	}
	for _, asset := range []string{baseusdc.AssetID, chainassets.BaseSepoliaETH} {
		for _, other := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/beneficiary_%t", asset, other), func(t *testing.T) { runBaseDepositLive(t, asset, other, true) })
		}
	}
}
func runBaseDepositLive(t *testing.T, asset string, forOther, admitOnly bool) {
	raw, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_BASE_DEPOSIT_KEY_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	var keys map[string]string
	if err = json.Unmarshal(raw, &keys); err != nil {
		t.Fatal(err)
	}
	read := func(role, addr string) *ecdsa.PrivateKey {
		k, e := crypto.HexToECDSA(strings.TrimPrefix(keys[role], "0x"))
		if e != nil || !strings.EqualFold(crypto.PubkeyToAddress(k.PublicKey).Hex(), addr) {
			t.Fatal("wrong dedicated test key", role)
		}
		return k
	}
	const wallet = "0xecd14F7586f5053CECae148Ae26309C2277D86A8"
	const payer = "0xa59C992Aa84657df4EbFF6F04E11a1632f6DB1FA"
	userKey := read("user", wallet)
	resource := fmt.Sprintf("bd_%t_%t_%t", asset == chainassets.BaseSepoliaETH, forOther, admitOnly)
	db, users := userDatabase(t, resource)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'base-dev'),(2,'beneficiary')")
	client := redis.NewClient(&redis.Options{Addr: testenv.RedisAddress, Password: os.Getenv("DEXWALLET_REDIS_PASSWORD")})
	defer client.Close()
	ns := testRun.Name("redis", resource)
	rpc := os.Getenv("DEXWALLET_TEST_BASE_DEPOSIT_RPC")
	if rpc == "" {
		rpc = "https://sepolia.base.org"
	}
	now := time.Now().Unix()
	cfg := chainassets.DepositQuoteConfig{Version: "base-test", BaseUSDCBeneficiary: forOther && asset == baseusdc.AssetID, AsOf: now - 10, ValidUntil: now + 3600, BaseUSDCExecutionWindow: 5 * time.Minute, BaseUSDC: &chainassets.BaseDepositFeeConfig{Recipient: payer, FeePayer: payer}, Assets: []chainassets.DepositQuoteRate{{AssetID: baseusdc.AssetID, USDPerCoin: "0.98", EstimatedGas: "0"}, {AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "2000", EstimatedGas: "0"}}}
	if asset == chainassets.BaseSepoliaETH {
		cfg.BaseETHBeneficiary = forOther
		cfg.BaseETH = cfg.BaseUSDC
		cfg.BaseETHExecutionWindow = 5 * time.Minute
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: rpc}}, DepositQuotes: &cfg}, chainassets.NewRedisLimiter(client, ns, 30))
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	ctx := context.Background()
	conn := sqlx.NewSqlConnFromDB(db)
	ledger := account.New(accounts.NewUserAccountModel(conn))
	mustExec(t, db, "INSERT INTO user_account(user_id,kind,balance) VALUES(1,'usd_balance',1)")
	runner := transaction.New(db)
	quotes := deposit.NewConfirmations(conn, client, ns)
	orders := deposit.NewBaseOrders(conn, quotes, users, runner, chain, ledger)
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	var q chainassets.DepositPreview
	creditUser := int64(1)
	if forOther {
		creditUser = 2
		// Bound both the inclusive USD quote and the independent on-chain limits below.
		grossUSD := "0.02"
		if admitOnly {
			grossUSD = "0.10"
		}
		q, err = chain.PreviewBeneficiaryDeposit(ctx, 1, chainassets.DepositBeneficiary{UserID: creditUser, Idx: "01234567890123456"}, asset, grossUSD, wallet)
	} else {
		q, err = chain.PreviewWalletDeposit(ctx, 1, asset, "0.01", wallet)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = deposit.OfferBaseGasReserve(ctx, ledger, 1, &q); err != nil {
		t.Fatal(err)
	}
	q, err = quotes.Offer(ctx, 1, q)
	if err != nil {
		t.Fatal(err)
	}
	if q.FeeFundingPending {
		t.Fatal("isolated test payer could not fund deposit fee reserve")
	}
	if _, err = quotes.Confirm(ctx, 1, q.QuoteIdx); err != nil {
		t.Fatal(err)
	}
	auth, err := q.BaseAuthorization()
	if err != nil {
		t.Fatal(err)
	}
	maxGross := int64(120000)
	if asset == chainassets.BaseSepoliaETH {
		maxGross = 12000000000000
		if admitOnly {
			maxGross = 55000000000000
		}
	}
	cap, err := q.BaseFeeLimitWei()
	if err != nil || cap.Cmp(big.NewInt(50000000000000)) > 0 || auth.Amount.Cmp(big.NewInt(maxGross)) > 0 {
		t.Fatal("outside dedicated test budget")
	}
	sig, err := crypto.Sign(auth.Digest().Bytes(), userKey)
	if err != nil {
		t.Fatal(err)
	}
	sig[64] += 27
	if _, err = orders.Authorize(ctx, actor, q.QuoteIdx, hexutil.Encode(sig), ""); err == nil {
		t.Fatal("admitted signature without separate fee consent")
	}
	accepted, err := orders.Authorize(ctx, actor, q.QuoteIdx, hexutil.Encode(sig), q.BaseFailureFeeCapUSD)
	if err != nil || accepted.State != deposit.Accepted || accepted.BeneficiaryIdx != q.Beneficiary.PublicIdx() {
		t.Fatal("admit", err)
	}

	if admitOnly {
		replay, err := orders.Authorize(ctx, actor, q.QuoteIdx, hexutil.Encode(sig), q.BaseFailureFeeCapUSD)
		if err != nil || replay.Id != accepted.Id || replay.TxHash.Valid || !replay.FailureFeeCapUsd.Valid || replay.FailureFeeCapUsd.Decimal.StringFixed(2) != q.BaseFailureFeeCapUSD {
			t.Fatal("isolated admission replay", err)
		}
		var hold string
		if err = db.QueryRow("SELECT CAST(held_balance AS DECIMAL(20,2)) FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&hold); err != nil || hold != q.BaseFailureFeeCapUSD {
			t.Fatal("original payer reserve", hold, err)
		}
		t.Logf("payer reserve USD=%s sponsor transaction unsigned", hold)
		return
	}

	node := &lostBaseDepositAck{Service: chain}
	w := deposit.NewBaseExecution(conn, runner, ledger, node)
	budget := deposit.BaseBudget{Recipient: payer, USDCAtoms: auth.Amount, MaxFeeWei: cap}
	if asset == chainassets.BaseSepoliaETH {
		budget.ETHWei = auth.Amount
		budget.USDCAtoms = nil
	}
	o, err := w.Step(ctx, q.QuoteIdx, budget, read("sponsor", payer))
	if err != nil || !o.TxHash.Valid || node.sent != 0 {
		t.Fatal("persist before broadcast", err)
	}
	id := o.TxHash.String
	t.Logf("Base deposit order=%s tx=%s gross=%s fee_cap_wei=%s", q.QuoteIdx, id, q.PayQuantity, cap)
	_, err = w.Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil)
	if !errors.Is(err, errLostBaseDepositAck) {
		t.Fatal("broadcast", err)
	}
	history := chain
	if asset == chainassets.BaseSepoliaETH {
		traceRPC := os.Getenv("DEXWALLET_TEST_BASE_DEPOSIT_TRACE_RPC")
		if traceRPC != "" {
			history, err = chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: traceRPC}}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer history.Close()
		}
	}
	w = deposit.NewBaseExecution(conn, runner, ledger, history)
	until := time.Now().Add(35 * time.Minute)
	for time.Now().Before(until) {
		time.Sleep(12 * time.Second)
		o, err = w.Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil)
		if err != nil {
			t.Log("observation", err)
			continue
		}
		if o.TxHash.String != id || o.State == deposit.BaseReview {
			t.Fatal("unexpected Base result", o.State, o.ActualFeeWei)
		}
		if o.State != deposit.BaseCredited {
			continue
		}
		replay, err := w.Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil)
		if err != nil || replay.CreditVoucherId != o.CreditVoucherId {
			t.Fatal("settlement replay", err)
		}
		var beneficiaryBalance string
		if err := db.QueryRow("SELECT CAST(balance AS DECIMAL(20,2)) FROM user_account WHERE user_id=? AND kind='usd_balance'", creditUser).Scan(&beneficiaryBalance); err != nil {
			t.Fatal(err)
		}
		want := o.CreditedUsd.Decimal
		if forOther {
			var available, held string
			if err := db.QueryRow("SELECT CAST(balance AS DECIMAL(20,2)),CAST(held_balance AS DECIMAL(20,2)) FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&available, &held); err != nil || available != "1.00" || held != "0.00" {
				t.Fatal("payer reserve not returned", available, held, err)
			}
		} else {
			want = want.Add(decimal.NewFromInt(1))
		}
		if beneficiaryBalance != want.StringFixed(2) || o.FailureFeeOutcome != "covered_on_chain" {
			t.Fatal("credit or reserve outcome", beneficiaryBalance, o.FailureFeeOutcome)
		}

		t.Logf("finalized order=%s tx=%s height=%d fee_wei=%s credited_usd=%s entries=1", q.QuoteIdx, id, o.FinalizedHeight, o.ActualFeeWei, o.CreditedUsd.Decimal.StringFixed(2))
		return
	}
	t.Fatal("finality deadline", id)
}
