//go:build integration

package integration

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/auth"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func TestMerchantBaseUSDCSepolia(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_BASE_USDC_EXECUTE") != "1" {
		t.Skip("explicit Base Sepolia merchant transfer and platform-funded change required")
	}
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
	userKey, sponsor := read("user", wallet), read("sponsor", payer)
	resource := "merchant_base_usdc"
	db, users := userDatabase(t, resource)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	seedBaseMerchant(t, db)
	conn, tx := sqlx.NewSqlConnFromDB(db), transaction.New(db)
	ledger := account.New(accounts.NewUserAccountModel(conn))
	client := redis.NewClient(&redis.Options{Addr: testenv.RedisAddress, Password: os.Getenv("DEXWALLET_REDIS_PASSWORD")})
	defer client.Close()
	ns := testRun.Name("redis", resource)
	service, err := bo.New(bo.Config{AdminSecret: strings.Repeat("a", 32), MerchantSecret: strings.Repeat("m", 32)}, auth.Config{Secret: strings.Repeat("s", 32)}, conn, tx, users, nil, client, ns, strings.Repeat("i", 32), nil, ledger, true)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 85*time.Minute)
	defer cancel()
	rpc := os.Getenv("DEXWALLET_TEST_BASE_DEPOSIT_RPC")
	if rpc == "" {
		rpc = "https://sepolia.base.org"
	}
	now := time.Now().Unix()
	cfg := chainassets.DepositQuoteConfig{Version: "base-test", BaseUSDCBeneficiary: false, AsOf: now - 10, ValidUntil: now + 3600, BaseUSDCExecutionWindow: 5 * time.Minute, BaseUSDC: &chainassets.BaseDepositFeeConfig{Recipient: payer, FeePayer: payer}, Assets: []chainassets.DepositQuoteRate{{AssetID: baseusdc.AssetID, USDPerCoin: "0.98", EstimatedGas: "0"}, {AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "2000", EstimatedGas: "0"}}}
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: rpc}}, DepositQuotes: &cfg}, chainassets.NewRedisLimiter(client, ns, 30))
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()

	const token = "00000000000000000000000000000001"
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) VALUES(1,'base-1','Shop','Book',0.01,15,'chain,balance',?,'https://example.test','open',TIMESTAMPADD(MINUTE,15,UTC_TIMESTAMP(3)))`, token)
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	q, err := service.QuoteBaseUSDC(ctx, chain, actor, token, wallet)
	if err != nil {
		t.Fatal(err)
	}
	a, err := q.BaseAuthorization()
	if err != nil {
		t.Fatal(err)
	}
	cap, err := q.BaseFeeLimitWei()
	const gasLimitWei = 50000000000000
	if err != nil || cap.Cmp(big.NewInt(gasLimitWei)) > 0 || a.Amount.Cmp(big.NewInt(120000)) > 0 {
		t.Fatal("outside dedicated Base test budget", err)
	}
	sig, err := crypto.Sign(a.Digest().Bytes(), userKey)
	if err != nil {
		t.Fatal(err)
	}
	sig[64] += 27
	signature := hexutil.Encode(sig)
	row, err := service.AuthorizeBaseUSDC(ctx, chain, actor, token, q.QuoteIdx, signature)
	if err != nil || row.State != bo.OrderProcessing {
		t.Fatal("admission", err)
	}
	node := deposit.NewBaseExecution(conn, tx, ledger, chain)
	budget := deposit.BaseBudget{MerchantOrderIdx: q.MerchantOrderIdx, Recipient: payer, USDCAtoms: a.Amount, MaxFeeWei: cap}
	saved, err := node.Step(ctx, q.QuoteIdx, budget, sponsor)
	if err != nil || !saved.TxHash.Valid {
		t.Fatal("save original merchant transaction", err, saved)
	}
	t.Logf("order=%s quote=%s signed=%s gross=%s cap_wei=%s", q.MerchantOrderIdx, q.QuoteIdx, saved.TxHash.String, q.PayQuantity, cap)
	send, err := chainsend.NewBase(conn, payer, chain, chainreceipt.NewBase(conn, tx, chain))
	if err != nil {
		t.Fatal(err)
	}
	for ctx.Err() == nil {
		o, e := node.Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil)
		if e != nil {
			t.Log("observe original", e)
		} else if o.State == deposit.BaseMerchantFailed {
			t.Fatal("payment failed", o)
		} else if o.State == deposit.BaseCredited {
			if !o.CreditVoucherId.Valid || !o.CreditedUsd.Valid || o.CreditedUsd.Decimal.StringFixed(2) != "0.01" {
				t.Fatal("merchant credit", o)
			}
			if dir := os.Getenv("DEXWALLET_TEST_MERCHANT_BASE_EVIDENCE_DIR"); dir != "" {
				e, err := chain.ReadBaseEvidence(ctx, chainassets.BaseSepolia, o.TxHash.String)
				if err != nil {
					t.Fatal(err)
				}
				data, _ := json.MarshalIndent(map[string]any{"quote": q, "signature": signature, "wire": o.SignedWire, "evidence": e}, "", "  ")
				if err = os.WriteFile(filepath.Join(dir, "payment.json"), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			t.Logf("credited merchant=0.01 USD height=%d fee_wei=%s", o.FinalizedHeight, o.ActualFeeWei)
			break
		}
		time.Sleep(12 * time.Second)
	}
	if ctx.Err() != nil {
		t.Fatal(ctx.Err())
	}
	var hash string
	for ctx.Err() == nil {
		change, e := node.MerchantChange(ctx, q.QuoteIdx, q.MerchantOrderIdx, chain, send, big.NewInt(gasLimitWei), sponsor)
		if e != nil {
			t.Log("observe change", e)
		} else {
			if change == nil {
				t.Fatal("test requires positive change")
			}
			if hash == "" {
				hash = change.TxHash
				t.Logf("change tx=%s atoms=%s", hash, change.TokenAtoms)
			}
			if change.TxHash != hash {
				t.Fatal("change hash changed")
			}
			if change.State == chainsend.BaseConfirmed {
				again, e := node.MerchantChange(ctx, q.QuoteIdx, q.MerchantOrderIdx, chain, send, nil, nil)
				if e != nil || again.TxHash != hash {
					t.Fatal("change replay", e)
				}
				row, e = service.Checkout(ctx, token)
				if e != nil || row.State != bo.OrderPaid {
					t.Fatal("merchant status", e)
				}
				st, e := service.CheckoutStatus(ctx, row, actor)
				if e != nil || st.Base.RefundState != chainsend.BaseConfirmed || st.Base.RefundHash != hash || st.PaymentIdx == "" {
					t.Fatal("payer receipt", st, e)
				}
				other, e := service.CheckoutStatus(ctx, row, user.Actor{UserID: 2})
				if e != nil || other.Base.Hash != "" {
					t.Fatal("private receipt", e)
				}
				var balance string
				if e = db.QueryRow("SELECT balance_usd FROM merchant_payable WHERE merchant_id=1").Scan(&balance); e != nil || balance != "0.01" {
					t.Fatal(balance, e)
				}
				t.Logf("final receipt %+v", st.Base)
				return
			}
		}
		time.Sleep(12 * time.Second)
	}
	t.Fatal(ctx.Err())
}

func seedBaseMerchant(t *testing.T, db *sql.DB) {
	t.Helper()
	mustExec(t, db, "INSERT INTO merchant_user(email,password_hash) VALUES('shop@example.test','unused')")
	mustExec(t, db, "INSERT INTO merchant_enterprise(main_account_id) VALUES(1)")
	mustExec(t, db, "INSERT INTO merchant_profile(enterprise_id,state,revision,details_json) VALUES(1,'active',1,'{}')")
}
