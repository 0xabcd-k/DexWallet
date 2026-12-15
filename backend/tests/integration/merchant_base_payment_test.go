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
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type baseMerchantTestRPC struct {
	*chainassets.Service
	history *chainassets.Service
}

func (r baseMerchantTestRPC) ReadBaseDepositETHEvidence(ctx context.Context, network, hash string) (chainassets.BaseEvidence, error) {
	return r.history.ReadBaseDepositETHEvidence(ctx, network, hash)
}

func TestMerchantBaseUSDCSepolia(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_BASE_USDC_EXECUTE") != "1" {
		t.Skip("explicit Base Sepolia merchant transfer and platform-funded change required")
	}
	testMerchantBaseSepolia(t, baseusdc.AssetID, false)
}
func TestMerchantBaseETHSepolia(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_MERCHANT_BASE_ETH_EXECUTE") != "1" {
		t.Skip("explicit native ETH merchant test required")
	}
	testMerchantBaseSepolia(t, chainassets.BaseSepoliaETH, false)
}
func TestCombinedBaseETHSepolia(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_BASE_ETH_EXECUTE") != "1" {
		t.Skip("explicit combined Base Sepolia ETH payment and return required")
	}
	testMerchantBaseSepolia(t, chainassets.BaseSepoliaETH, true)
}
func TestCombinedBaseUSDCSepolia(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_BASE_USDC_EXECUTE") != "1" {
		t.Skip("explicit combined Base Sepolia USDC payment and return required")
	}
	testMerchantBaseSepolia(t, baseusdc.AssetID, true)
}

func testMerchantBaseSepolia(t *testing.T, asset string, combined bool) {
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
	native := asset == chainassets.BaseSepoliaETH
	resource := "merchant_base_usdc"
	if combined && !native {
		resource = "combined_base_usdc"
	} else if combined {
		resource = "combined_base_eth"
	} else if native {
		resource = "merchant_base_eth"
	}
	db, users := userDatabase(t, resource)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	mustExec(t, db, "INSERT INTO user_account(user_id,kind,balance) VALUES(1,'usd_balance',0.20)")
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
	if native {
		cfg.BaseETH = cfg.BaseUSDC
		cfg.BaseETHExecutionWindow = 5 * time.Minute
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: rpc}}, DepositQuotes: &cfg}, chainassets.NewRedisLimiter(client, ns, 30))
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()

	const token = "00000000000000000000000000000001"
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) VALUES(1,'base-1','Shop','Book',0.01,15,'chain,balance',?,'https://example.test','open',TIMESTAMPADD(MINUTE,15,UTC_TIMESTAMP(3)))`, token)
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	quote, authorize := service.QuoteBaseUSDC, service.AuthorizeBaseUSDC
	if native {
		quote, authorize = service.QuoteBaseETH, service.AuthorizeBaseETH
	}
	total := "0.01"
	var q chainassets.DepositPreview
	if combined {
		total = "0.02"
		mustExec(t, db, "UPDATE merchant_order SET amount_usd=?,methods='combined' WHERE share_token=?", total, token)
		v, e := service.OfferCombinedBase(ctx, chain, actor, asset, token, "0.01", wallet)
		if e != nil || v.InsufficientUSD || v.Estimate.InsufficientAsset {
			t.Fatal("combined estimate", e, v.InsufficientUSD, v.Estimate.InsufficientAsset)
		}
		offer := v.Estimate.Snapshot
		caps := chainassets.BaseGasConsent{PaymentUSD: offer.BasePaymentCapUSD, ChangeUSD: offer.BaseChangeCapUSD}
		row, e := service.ReserveCombinedBase(ctx, chain, actor, asset, token, offer.QuoteIdx, "0.01", caps)
		if e != nil || !row.CombinedBaseId.Valid {
			t.Fatal("combined reservation", e)
		}
		q, err = service.PrepareCombinedBase(ctx, chain, actor, asset, token, offer.QuoteIdx)
		authorize = func(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, idx, signature string, caps chainassets.BaseGasConsent) (model.MerchantOrder, error) {
			return service.AuthorizeCombinedBase(ctx, chain, actor, asset, token, idx, signature, caps)
		}
	} else {
		q, err = quote(ctx, chain, actor, token, wallet, true)
	}
	if err != nil {
		t.Fatal(err)
	}
	if q.FeeFundingPending {
		t.Fatal("isolated payer cannot fund the two fee reserves within the test budget")
	}
	a, err := q.BaseAuthorization()
	if err != nil {
		t.Fatal(err)
	}
	cap, err := q.BaseFeeLimitWei()
	const gasLimitWei = 50000000000000
	if err != nil || cap.Cmp(big.NewInt(gasLimitWei)) > 0 || (!native && a.Amount.Cmp(big.NewInt(120000)) > 0) || (native && a.Amount.Cmp(big.NewInt(55000000000000)) > 0) {
		t.Fatal("outside dedicated Base test budget", err)
	}
	sig, err := crypto.Sign(a.Digest().Bytes(), userKey)
	if err != nil {
		t.Fatal(err)
	}
	sig[64] += 27
	signature := hexutil.Encode(sig)
	row, err := authorize(ctx, chain, actor, token, q.QuoteIdx, signature, chainassets.BaseGasConsent{PaymentUSD: q.BasePaymentCapUSD, ChangeUSD: q.BaseChangeCapUSD})
	if err != nil || row.State != bo.OrderProcessing {
		t.Fatal("admission", err)
	}
	// The public submission endpoint may reject debug_traceTransaction.
	// Use the same independent history RPC as tools/base_deposit_sepolia.
	history := chain
	if native {
		endpoint := os.Getenv("DEXWALLET_TEST_BASE_TRACE_RPC")
		if endpoint == "" {
			endpoint = "https://base-testnet.api.pocket.network"
		}
		history, err = chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: endpoint}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer history.Close()
	}
	node := deposit.NewBaseExecution(conn, tx, ledger, baseMerchantTestRPC{chain, history})
	budget := deposit.BaseBudget{MerchantOrderIdx: q.MerchantOrderIdx, Recipient: payer, USDCAtoms: a.Amount, MaxFeeWei: cap}
	if native {
		budget.ETHWei, budget.USDCAtoms = a.Amount, nil
	}
	saved, err := node.Step(ctx, q.QuoteIdx, budget, sponsor)
	if err != nil || !saved.TxHash.Valid {
		t.Fatalf("saving original merchant transaction for quote %s: %v", q.QuoteIdx, err)
	}
	t.Logf("order=%s quote=%s signed=%s gross=%s cap_wei=%s", q.MerchantOrderIdx, q.QuoteIdx, saved.TxHash.String, q.PayQuantity, cap)
	send, err := chainsend.NewBase(conn, payer, chain, chainreceipt.NewBase(conn, tx, chain))
	if err != nil {
		t.Fatal(err)
	}
	send.WithChangeSettlement(node.SettleMerchantChange)
	for ctx.Err() == nil {
		o, e := node.Step(ctx, q.QuoteIdx, deposit.BaseBudget{}, nil)
		if e != nil {
			t.Log("observe original", e)
		} else if o.State == deposit.BaseMerchantFailed {
			t.Fatalf("merchant payment released: quote=%s hash=%s finalized_height=%d fee_wei=%s", q.QuoteIdx, o.TxHash.String, o.FinalizedHeight, o.ActualFeeWei)
		} else if o.State == deposit.BaseCredited {
			if !o.CreditVoucherId.Valid || !o.CreditedUsd.Valid || o.CreditedUsd.Decimal.StringFixed(2) != total {
				t.Fatal("merchant credit", o)
			}
			if dir := os.Getenv("DEXWALLET_TEST_MERCHANT_BASE_EVIDENCE_DIR"); dir != "" {
				read := chain.ReadBaseEvidence
				if native {
					read = history.ReadBaseDepositETHEvidence
				}
				e, err := read(ctx, chainassets.BaseSepolia, o.TxHash.String)
				if err != nil {
					t.Fatal(err)
				}
				data, _ := json.MarshalIndent(map[string]any{"quote": q, "signature": signature, "wire": o.SignedWire, "evidence": e}, "", "  ")
				if err = os.WriteFile(filepath.Join(dir, "payment.json"), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			t.Logf("credited merchant=%s USD height=%d fee_wei=%s", total, o.FinalizedHeight, o.ActualFeeWei)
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
				t.Logf("change tx=%s token_atoms=%s wei=%s", hash, change.TokenAtoms, change.WeiAmount)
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
				if e = db.QueryRow("SELECT balance_usd FROM merchant_payable WHERE merchant_id=1").Scan(&balance); e != nil || balance != total {
					t.Fatal(balance, e)
				}
				if combined {
					var intact bool
					if e = db.QueryRow("SELECT balance=0.19-? AND held_balance=0 FROM user_account WHERE user_id=1 AND kind='usd_balance'", st.Base.ChangeChargedUSD).Scan(&intact); e != nil || !intact || !row.CombinedBaseId.Valid || st.Base.PaymentChargedUSD != "0.00" || st.Base.ChangeChargedUSD == "" {
						t.Fatal("combined principal and gas settlement", e, st.Base)
					}
					if _, e = authorize(ctx, chain, actor, token, q.QuoteIdx, signature, chainassets.BaseGasConsent{PaymentUSD: q.BasePaymentCapUSD, ChangeUSD: q.BaseChangeCapUSD}); e != nil {
						t.Fatal("admission replay", e)
					}
				}
				if st.Base.AssetID != asset {
					t.Fatal("wrong settled asset", st.Base)
				}
				if dir := os.Getenv("DEXWALLET_TEST_MERCHANT_BASE_EVIDENCE_DIR"); dir != "" {
					evidence, err := chain.ReadBaseEvidence(ctx, chainassets.BaseSepolia, hash)
					if err != nil {
						t.Fatal(err)
					}
					data, err := json.MarshalIndent(evidence, "", "  ")
					if err != nil {
						t.Fatal(err)
					}
					if err = os.WriteFile(filepath.Join(dir, "change.json"), data, 0600); err != nil {
						t.Fatal(err)
					}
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
