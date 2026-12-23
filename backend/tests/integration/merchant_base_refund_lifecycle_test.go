//go:build integration

package integration

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"encoding/json"
	"math/big"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Replace the archived transaction with an equivalent signed test order. Neither
// signing key is persisted and the only endpoint is the local fee simulator.
func offlineBaseRefundKeys(t *testing.T, db *sql.DB, q chainassets.DepositPreview) *ecdsa.PrivateKey {
	t.Helper()
	payer, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sponsor, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	q.WalletAddress = crypto.PubkeyToAddress(payer.PublicKey).Hex()
	q.FeePayer = strings.ToLower(crypto.PubkeyToAddress(sponsor.PublicKey).Hex())
	q.Recipient = q.FeePayer
	proof, err := q.BaseAuthorization()
	if err != nil {
		t.Fatal(err)
	}
	sig, err := crypto.Sign(proof.Digest().Bytes(), payer)
	if err != nil {
		t.Fatal(err)
	}
	sig[64] += 27
	signature := hexutil.Encode(sig)
	data, err := proof.Data(signature)
	if err != nil {
		t.Fatal(err)
	}
	coin := "eth"
	if q.AssetID == baseusdc.AssetID {
		coin = "usdc"
	}
	if q.CombinedBalanceUSD != "" {
		coin = "combined-" + coin
	}
	original := &readBaseOrder(t, coin).tx
	raw := types.NewTx(&types.DynamicFeeTx{ChainID: original.ChainId(), To: original.To(), Nonce: original.Nonce(), Gas: 100000, GasFeeCap: big.NewInt(1000000), GasTipCap: big.NewInt(1), Data: data})
	signed, err := types.SignTx(raw, types.LatestSignerForChainID(raw.ChainId()), sponsor)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := signed.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	snap, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "UPDATE deposit_quote_confirmation SET snapshot_json=? WHERE quote_idx=?", snap, q.QuoteIdx)
	if q.CombinedBalanceUSD != "" {
		mustExec(t, db, "UPDATE merchant_combined_base_quote SET snapshot_json=? WHERE quote_idx=?", snap, q.QuoteIdx)
	}
	mustExec(t, db, "UPDATE base_deposit_order SET user_signature=?,signed_wire=?,sponsor=?,tx_hash=? WHERE quote_idx=?", signature, hexutil.Encode(wire), q.FeePayer, signed.Hash().Hex(), q.QuoteIdx)
	return sponsor
}

func observeBaseRefund(t *testing.T, db *sql.DB, ctx context.Context, exec *bo.BasePayouts, idx string, success bool) {
	t.Helper()
	settle := baseRefundObservation(t, db, ctx, exec, idx, success)
	for range 2 {
		if err := settle(); err != nil {
			t.Fatal("verify refund", err)
		}
	}
}

func baseRefundObservation(t *testing.T, db *sql.DB, ctx context.Context, exec *bo.BasePayouts, idx string, success bool) func() error {
	t.Helper()
	r, err := exec.Find(ctx, idx)
	if err != nil {
		t.Fatal(err)
	}
	var wire, request string
	if err = db.QueryRow("SELECT signed_tx,request_key FROM base_payout WHERE id=?", r.PayoutId.Int64).Scan(&wire, &request); err != nil {
		t.Fatal(err)
	}
	var tx types.Transaction
	if err = tx.UnmarshalBinary(hexutil.MustDecode(wire)); err != nil {
		t.Fatal(err)
	}
	if tx.Hash().Hex() != r.PayoutHash {
		t.Fatal("signed transaction hash")
	}
	if r.AssetId == baseusdc.AssetID {
		to, amount, ok := baseusdc.ParseTransfer(&tx)
		if !ok || to != common.HexToAddress(r.Recipient) || amount.String() != "10205" || tx.Value().Sign() != 0 {
			t.Fatal("wrong USDC refund intent")
		}
	} else if strings.ToLower(tx.To().Hex()) != r.Recipient || tx.Value().String() != "5000000000000" || len(tx.Data()) != 0 {
		t.Fatal("wrong refund intent")
	}
	obs := changeObserver{&historicalBaseDeposit{hash: r.PayoutHash, e: returnEvidence(t, &tx, time.Now().Unix(), success)}}
	conn := sqlx.NewSqlConnFromDB(db)
	send, err := chainsend.NewBase(conn, r.Sender, obs, chainreceipt.NewBase(conn, transaction.New(db), obs))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = send.Step(ctx, request); err == nil {
		t.Fatal("accepted refund without settlement handler")
	}
	send.WithMerchantRefund(exec.Settle)
	// A canonical receipt alone cannot authorize settlement before finality.
	final := obs.e.Finalized
	obs.e.Finalized = json.RawMessage(`{"number":"0x63","hash":"0x0000000000000000000000000000000000000000000000000000000000000001"}`)
	if _, err = send.Step(ctx, request); err == nil {
		t.Fatal("unfinalized payout")
	}
	if r, err = exec.Find(ctx, idx); err != nil || r.State != bo.BaseRefundPaying {
		t.Fatal("premature settlement", r.State, err)
	}
	obs.e.Finalized = final
	if success && r.AssetId == baseusdc.AssetID {
		// A successful contract call without the token transfer is not proof of delivery.
		receipt := obs.e.Receipt
		var missing map[string]json.RawMessage
		if err = json.Unmarshal(receipt, &missing); err != nil {
			t.Fatal(err)
		}
		missing["logs"] = json.RawMessage("[]")
		if obs.e.Receipt, err = json.Marshal(missing); err != nil {
			t.Fatal(err)
		}
		if _, err = send.Step(ctx, request); err == nil {
			t.Fatal("accepted USDC refund without transfer log")
		}
		if r, err = exec.Find(ctx, idx); err != nil || r.State != bo.BaseRefundPaying || r.VoucherId.Valid {
			t.Fatal("settled without transfer log", r.State, err)
		}
		obs.e.Receipt = receipt
	}
	return func() error { _, err := send.Step(ctx, request); return err }
}

func TestMerchantBaseETHRefundLifecycle(t *testing.T)  { checkBaseRefundLifecycle(t, "eth") }
func TestMerchantBaseUSDCRefundLifecycle(t *testing.T) { checkBaseRefundLifecycle(t, "usdc") }
func checkBaseRefundLifecycle(t *testing.T, coin string) {
	for _, bearer := range []string{bo.BaseFeeMerchant, bo.BaseFeePlatform} {
		t.Run(bearer, func(t *testing.T) {
			db, svc, ctx, q, _ := merchantBaseOrderFixture(t, coin+"_refund_"+bearer, readBaseOrder(t, coin))
			sponsor := offlineBaseRefundKeys(t, db, q)
			nonce := new(atomic.Uint64)
			chain := baseReturnFeeNode(t, strings.ToLower(crypto.PubkeyToAddress(sponsor.PublicKey).Hex()), nonce)
			mustExec(t, db, "UPDATE merchant_payable SET balance_usd=1")
			mustExec(t, db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
			reviewer := reviewAdmin(t, db, svc, testRun.Name("redis", coin+"_refund_"+bearer))
			check := func(balance, held string, num int) {
				checkRefundStatement(t, ctx, svc, held, num)
				// This fixture seeds extra payable directly. Only that drift is expected.
				stats, issues, e := svc.AdminReconciliation(ctx, reviewer, bo.ReconcileAll, 1)
				if e != nil || len(issues) != 1 || issues[0].Kind != bo.ReconcilePayable || !stats.RefundHeld.Equal(decimal.RequireFromString(held)) {
					t.Fatal("Base refund reconciliation", stats, issues, e)
				}
				t.Helper()
				var ok bool
				err := db.QueryRow(`SELECT balance_usd=? AND refund_held_usd=? AND
      (SELECT COUNT(*) FROM ledger_voucher)=1+? AND
      (SELECT COUNT(*) FROM event_outbox WHERE kind='merchant.base_refunded' AND version=2)=? AND
      (SELECT COUNT(*) FROM merchant_delivery WHERE base_refund_id IS NOT NULL AND event_version=2)=?
      FROM merchant_payable WHERE merchant_id=1`, balance, held, num, num, num).Scan(&ok)
				if err != nil || !ok {
					t.Fatal("refund ledger and notification", balance, held, num, err)
				}
			}
			preview := func() bo.ApplyBaseRefund {
				t.Helper()
				if coin == "usdc" {
					v, err := svc.PreviewMerchantBaseUSDCRefund(ctx, chain, "book")
					if err != nil || v.QuoteIdx == "" || v.PrincipalUSDC != "0.010205" || v.FeeBudgetUSD != "0.04" || v.PrincipalUSD != "0.01" {
						t.Fatal("USDC refund terms", v, err)
					}
					return baseUSDCRefundApplication(v)
				}
				v, err := svc.PreviewMerchantBaseETHRefund(ctx, chain, "book")
				if err != nil || v.QuoteIdx == "" || v.FeeBudgetUSD != "0.04" || v.PrincipalUSD != "0.01" {
					t.Fatal("refund terms", v, err)
				}
				return baseRefundApplication(v)
			}
			admin := bo.Actor{Realm: bo.Super}
			expired := preview()
			mustExec(t, db, "UPDATE merchant_base_refund SET expires_at=UTC_TIMESTAMP(6)-INTERVAL 1 SECOND")
			if _, err := svc.ApplyBaseRefund(ctx, expired); err == nil {
				t.Fatal("expired quote accepted")
			}
			check("1", "0", 0)
			v, stale := preview(), preview()
			cmd := v
			mustExec(t, db, "UPDATE merchant_payable SET balance_usd=0.04")
			if _, err := svc.ApplyBaseRefund(ctx, cmd); err == nil {
				t.Fatal("reservation exceeded merchant funds")
			}
			check("0.04", "0", 0)
			mustExec(t, db, "UPDATE merchant_payable SET balance_usd=1")
			bad := cmd
			bad.FeeCapETH = "1"
			if _, err := svc.ApplyBaseRefund(ctx, bad); err == nil {
				t.Fatal("changed authorization")
			}
			if coin == "usdc" {
				bad = cmd
				bad.RefundUSDPerUSDC = "1"
				if _, err := svc.ApplyBaseRefund(ctx, bad); err == nil {
					t.Fatal("changed principal rate")
				}
				bad = cmd
				bad.PrincipalETH, bad.PrincipalUSDC, bad.RefundUSDPerUSDC = bad.PrincipalUSDC, "", ""
				if _, err := svc.ApplyBaseRefund(ctx, bad); err == nil {
					t.Fatal("USDC quote submitted as ETH")
				}
			}
			results := make(chan error, 2)
			for range 2 {
				go func() { _, e := svc.ApplyBaseRefund(ctx, cmd); results <- e }()
			}
			for range 2 {
				if err := <-results; err != nil {
					t.Fatal("concurrent requests", err)
				}
			}
			check("1", "0.05", 0)
			rows, err := svc.BaseRefunds(ctx, admin, bo.QueuePage{Page: 1})
			if err != nil || len(rows) != 1 || rows[0].State != bo.RefundPending {
				t.Fatal("review queue", len(rows), err)
			}
			approveBaseRefund(t, svc, ctx, v)
			cancel := bo.ReviewBaseRefund{RefundIdx: v.QuoteIdx, PaymentIdx: v.PaymentIdx, ExpectedState: bo.BaseRefundApproved, Decision: bo.RejectRefund, Reason: "withdraw before signing"}
			if _, err = svc.ReviewBaseRefund(ctx, admin, cancel); err != nil {
				t.Fatal(err)
			}
			if _, err = svc.ApplyBaseRefund(ctx, stale); err == nil {
				t.Fatal("old quote used after cancellation")
			}
			check("1", "0", 0)
			v = preview()
			approveBaseRefund(t, svc, ctx, v)
			exec := svc.BasePayouts()
			limit := big.NewInt(100000000000000)
			if _, err = exec.Sign(ctx, chain, v.QuoteIdx, "", sponsor, big.NewInt(1)); err == nil {
				t.Fatal("insufficient operator limit")
			}
			first, err := exec.Sign(ctx, chain, v.QuoteIdx, "", sponsor, limit)
			if err != nil {
				t.Fatal(err)
			}
			cancel.RefundIdx = v.QuoteIdx
			if _, err = svc.ReviewBaseRefund(ctx, admin, cancel); err == nil {
				t.Fatal("cancelled signed refund")
			}
			if _, err = exec.Sign(ctx, chain, v.QuoteIdx, first.PayoutHash, sponsor, limit); err == nil {
				t.Fatal("unresolved retry")
			}
			observeBaseRefund(t, db, ctx, exec, v.QuoteIdx, false)
			check("1", "0.05", 0)
			decision := bo.BaseRefundDecision{Bearer: bearer, Operator: "reviewer", Reason: "verified revert"}
			for range 2 {
				r, e := exec.Assess(ctx, v.QuoteIdx, first.PayoutHash, decision)
				if e != nil || r.State != bo.BaseRefundRetryReady {
					t.Fatal("assess", e, r.State)
				}
			}
			decision.Reason = "changed"
			if _, err = exec.Assess(ctx, v.QuoteIdx, first.PayoutHash, decision); err == nil {
				t.Fatal("changed decision")
			}
			nonce.Add(1)
			fee, err := svc.PreviewBaseRefundFee(ctx, chain, "book")
			if err != nil {
				t.Fatal(err)
			}
			balance, gas := "0.99", "0.00"
			if bearer == bo.BaseFeeMerchant {
				if fee.AddedETH != "0.0000042" || fee.AddedUSD != "0.01" || fee.QuoteIdx == "" {
					t.Fatal("increase", fee)
				}
				mustExec(t, db, "UPDATE merchant_payable SET balance_usd=0.05")
				if _, err = svc.AuthorizeBaseRefundFee(ctx, "book", fee.BaseRefundFeeConsent); err == nil {
					t.Fatal("unfunded increase")
				}
				check("0.05", "0.05", 0)
				mustExec(t, db, "UPDATE merchant_payable SET balance_usd=1")
				wrong := fee.BaseRefundFeeConsent
				wrong.AddedUSD = "0.00"
				if _, err = svc.AuthorizeBaseRefundFee(ctx, "book", wrong); err == nil {
					t.Fatal("incorrect USD increase")
				}
				for range 2 {
					if _, err = svc.AuthorizeBaseRefundFee(ctx, "book", fee.BaseRefundFeeConsent); err != nil {
						t.Fatal("increase", err)
					}
				}
				check("1", "0.06", 0)
				balance, gas = "0.98", "0.01"
			} else if fee.AddedETH != "0" || fee.QuoteIdx != "" {
				t.Fatal("platform fee charged to merchant", fee)
			}
			retry, err := exec.Sign(ctx, chain, v.QuoteIdx, first.PayoutHash, sponsor, limit)
			if err != nil || retry.PayoutHash == first.PayoutHash {
				t.Fatal("retry", err)
			}
			if _, err = exec.Advance(ctx, chain, v.QuoteIdx, first.PayoutHash); err == nil {
				t.Fatal("stale hash")
			}
			observeBaseRefund(t, db, ctx, exec, v.QuoteIdx, true)
			r, err := exec.Advance(ctx, chain, v.QuoteIdx, retry.PayoutHash)
			if err != nil || r.State != bo.RefundCompleted || r.ChargedFeeUsd.Decimal.StringFixed(2) != gas {
				t.Fatal("settle", r.State, r.ChargedFeeUsd, err)
			}
			if _, err = svc.ApplyBaseRefund(ctx, v); err != nil {
				t.Fatal("replayed original consent", err)
			}
			if coin == "usdc" {
				var ok bool
				if err = db.QueryRow("SELECT transfer_log_index IS NOT NULL AND wei_amount='0' AND token_atoms='10205' FROM base_payout WHERE id=?", r.PayoutId.Int64).Scan(&ok); err != nil || !ok {
					t.Fatal("USDC delivery evidence", err)
				}
				_, err = svc.PreviewMerchantBaseUSDCRefund(ctx, chain, "book")
			} else {
				_, err = svc.PreviewMerchantBaseETHRefund(ctx, chain, "book")
			}
			if err == nil {
				t.Fatal("second full refund")
			}
			check(balance, "0", 1)
			if bearer == bo.BaseFeeMerchant {
				// The debit still contains the cent charged for gas. Simulate an understated receipt.
				mustExec(t, db, "UPDATE merchant_base_refund SET charged_fee_usd=0 WHERE id=?", r.Id)
				_, issues, err := svc.AdminReconciliation(ctx, reviewer, bo.ReconcileDocument, 1)
				if err != nil || len(issues) != 1 || issues[0].Kind != bo.ReconcileBaseRefund || issues[0].Recorded.Sub(issues[0].Expected).String() != "-0.01" {
					t.Fatal("refund fee mismatch", issues, err)
				}
			}
		})
	}
}

func TestMerchantBaseRefundMigration(t *testing.T) {
	t.Run("ETH", func(t *testing.T) { checkMerchantBaseRefundMigration(t, "eth") })
	t.Run("USDC", func(t *testing.T) { checkMerchantBaseRefundMigration(t, "usdc") })
	t.Run("combined", func(t *testing.T) { checkMerchantBaseRefundMigration(t, "combined") })
	t.Run("combined_usdc", func(t *testing.T) { checkMerchantBaseRefundMigration(t, "combined_usdc") })
}

func checkMerchantBaseRefundMigration(t *testing.T, coin string) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "base_refund_"+coin)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(105); err != nil {
		t.Fatal(err)
	}
	seedBaseMerchant(t, db)
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
 VALUES(1,'book','Shop','Book',0.01,15,'chain',?,'https://example.test','paid',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE)`, strings.Repeat("b", 32))
	const pending = `INSERT INTO merchant_base_refund(order_id,previous_id,active_order_id,state,payment_hash,sender,recipient,principal_wei,usd_per_eth,
 principal_usd,original_cap_wei,fee_cap_wei,fee_cap_usd,expires_at,reason,submitted_at)
 VALUES(1,0,1,'pending','hash','platform','payer',5000000000000,'2000',0.01,5000,5000,0,UTC_TIMESTAMP(6)+INTERVAL 1 MINUTE,'requested',UTC_TIMESTAMP(6))`
	mustExec(t, db, pending)
	if _, err = db.Exec(pending); err == nil || !strings.Contains(err.Error(), "uk_base_refund_active") {
		t.Fatal("multiple active refunds", err)
	}
	if err = m.Migrate(106); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err = db.QueryRow("SELECT asset_id=? AND principal_atoms=5000000000000 AND usd_per_usdc='' AND usd_per_eth='2000' AND state='pending' FROM merchant_base_refund", chainassets.BaseSepoliaETH).Scan(&ok); err != nil || !ok {
		t.Fatal("legacy ETH terms changed", err)
	}
	if coin == "combined" || coin == "combined_usdc" {
		if err = m.Migrate(112); err != nil {
			t.Fatal(err)
		}
		if err = db.QueryRow("SELECT combined_base_id IS NULL AND balance_usd=0 AND principal_atoms=5000000000000 FROM merchant_base_refund").Scan(&ok); err != nil || !ok {
			t.Fatal("changed legacy ETH refund", err)
		}
		mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
		mustExec(t, db, `INSERT INTO merchant_combined_base_quote(quote_idx,order_id,payer_id,balance_usd,snapshot_json,state,expires_at)
 VALUES(?,1,1,3,'{}','offered',UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE)`, strings.Repeat("c", 32))
		mustExec(t, db, "UPDATE merchant_base_refund SET combined_base_id=1,balance_usd=3")
		if _, err = db.Exec("UPDATE merchant_base_refund SET asset_id=?,usd_per_usdc='1'", baseusdc.AssetID); err == nil || !strings.Contains(err.Error(), "ck_base_refund_combined") {
			t.Fatal("allowed unsupported combined asset", err)
		}
		if coin == "combined_usdc" {
			if err = m.Migrate(113); err != nil {
				t.Fatal(err)
			}
			mustExec(t, db, "UPDATE merchant_base_refund SET asset_id=?,usd_per_usdc='1.02',principal_atoms=10205", baseusdc.AssetID)
			if err = m.Migrate(112); err == nil || !strings.Contains(err.Error(), "ck_base_refund_combined") {
				t.Fatal("combined USDC downgrade was not blocked", err)
			}
			if err = db.QueryRow("SELECT combined_base_id=1 AND balance_usd=3 AND principal_atoms=10205 AND usd_per_usdc='1.02' FROM merchant_base_refund").Scan(&ok); err != nil || !ok {
				t.Fatal("lost combined USDC refund", err)
			}
			return
		}
		if err = m.Migrate(111); err == nil || !strings.Contains(err.Error(), "ck_base_combined_refund_rollback") {
			t.Fatal("missing rollback guard", err)
		}
		if err = db.QueryRow("SELECT combined_base_id=1 AND balance_usd=3 AND principal_atoms=5000000000000 FROM merchant_base_refund").Scan(&ok); err != nil || !ok {
			t.Fatal("lost combination refund", err)
		}
		return
	}
	if coin == "usdc" {
		mustExec(t, db, `INSERT INTO merchant_base_refund(order_id,previous_id,state,payment_hash,sender,recipient,asset_id,principal_atoms,usd_per_usdc,usd_per_eth,
			principal_usd,original_cap_wei,fee_cap_wei,fee_cap_usd,expires_at)
			VALUES(1,0,'quoted','hash','platform','payer',?,10205,'1.02','2400',0.01,5000,5000,0,UTC_TIMESTAMP(6)+INTERVAL 1 MINUTE)`, baseusdc.AssetID)
		if err = m.Migrate(105); err == nil || !strings.Contains(err.Error(), "ck_base_usdc_refund_rollback") {
			t.Fatal("USDC downgrade was not blocked", err)
		}
		if err = db.QueryRow("SELECT principal_atoms=10205 AND usd_per_usdc='1.02' FROM merchant_base_refund WHERE asset_id=?", baseusdc.AssetID).Scan(&ok); err != nil || !ok {
			t.Fatal("lost USDC refund", err)
		}
		return
	}
	if err = m.Migrate(105); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT principal_wei=5000000000000 AND usd_per_eth='2000' FROM merchant_base_refund").Scan(&ok); err != nil || !ok {
		t.Fatal("legacy ETH downgrade changed amount", err)
	}
	if err = m.Migrate(104); err == nil || !strings.Contains(err.Error(), "ck_base_refund_rollback") {
		t.Fatal("unprotected refund downgrade", err)
	}
	var n int
	if err = db.QueryRow("SELECT COUNT(*) FROM merchant_base_refund WHERE state='pending'").Scan(&n); err != nil || n != 1 {
		t.Fatal("lost refund", err)
	}
}
