//go:build integration

package integration

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// The order and signed dispatch were successful on testnet. Each failure
// below uses a modeled action, wallet balance and non-use checkpoint.
func TestMerchantTONSkippedRelay(t *testing.T) {
	for _, mode := range []string{"shortfall", "legacy_shortfall", "legacy_review", "combined_shortfall", "combined_ordinary"} {
		t.Run(mode, func(t *testing.T) {
			combined := strings.HasPrefix(mode, "combined_")
			ordinary := mode == "legacy_review" || mode == "combined_ordinary"
			var f struct {
				Original                                                   chainassets.DepositPreview
				QuoteIdx, UserSignature, OrderSignature, PlatformSignature string
				Evidence                                                   chainassets.TONEvidence
			}
			read := func(name string, dst any) {
				t.Helper()
				raw, err := os.ReadFile("../../logic/chainreceipt/testdata/" + name + ".json")
				if err != nil {
					t.Fatal(err)
				}
				if err = json.Unmarshal(raw, dst); err != nil {
					t.Fatal(err)
				}
			}
			if combined {
				read("ton-combined-usdt-dispatch", &f)
			} else {
				var order struct{ Original chainassets.DepositPreview }
				read("ton-merchant-usdt-return", &order)
				read("ton-merchant-usdt-dispatch", &f)
				f.Original = order.Original
			}
			q := f.Original
			userSig, _ := hex.DecodeString(f.UserSignature)
			platformSig, _ := hex.DecodeString(f.PlatformSignature)
			r, err := q.TONRelay(userSig, platformSig)
			if err != nil || q.QuoteIdx != f.QuoteIdx || r.Jetton == nil {
				t.Fatal("original USDT order", err)
			}
			const fee int64 = 410000
			const auditRoot = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
			ctx := context.Background()
			ledger := newLedger(t, "mer_relay_"+mode)
			db := ledger.db
			seedBaseMerchant(t, db)
			if _, err := ledger.post(funding(1, 1, "10.00")); err != nil {
				t.Fatal(err)
			}
			var failureHold, changeHold int64
			var principal any
			err = ledger.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
				var err error
				if combined {
					principal, err = ledger.accounts.Hold(ctx, tx, account.HoldRequest{UserID: 1, BusinessType: account.BusinessCombinedTONPrincipal, BusinessID: 1, Amount: decimal.RequireFromString(q.CombinedBalanceUSD)})
					if err != nil {
						return err
					}
				}
				failureHold, err = ledger.accounts.Hold(ctx, tx, account.HoldRequest{UserID: 1, BusinessType: account.BusinessTONMerchantFailure, BusinessID: 1, Amount: decimal.RequireFromString(q.TONFailureFeeCapUSD)})
				if err != nil {
					return err
				}
				changeHold, err = ledger.accounts.Hold(ctx, tx, account.HoldRequest{UserID: 1, BusinessType: account.BusinessTONMerchantChange, BusinessID: 1, Amount: decimal.RequireFromString(q.TONChangeCapUSD)})
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			amount, method, balance := q.TargetUSD, "chain", "0"
			if combined {
				amount, method, balance = "3.10", "combined", q.CombinedBalanceUSD
			}
			idx := q.QuoteIdx
			at, expires := time.UnixMilli(q.QuotedAt), time.UnixMilli(q.ExpiresAt)
			snapshot, _ := json.Marshal(q)
			mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)", idx, snapshot, expires, at)
			mustExec(t, db, "INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at,ton_quote_idx) VALUES(1,'order','Shop','Book',?,15,?,?,'https://example.test','processing',UTC_TIMESTAMP()+INTERVAL 15 MINUTE,?)", amount, method, strings.Repeat("b", 32), idx)
			mustExec(t, db, "INSERT INTO merchant_ton_fee_quote(quote_idx,order_id,payer_id,snapshot_json,reserved_at,accepted_at,expires_at,change_hold_id,failure_hold_id,combined_balance_usd,principal_hold_id) VALUES(?,1,1,'{}',?,?,?,?,?,?,?)", idx, at, at, expires, changeHold, failureHold, balance, principal)
			if combined {
				mustExec(t, db, "UPDATE merchant_order SET combined_ton_id=1 WHERE id=1")
			}
			mustExec(t, db, "INSERT INTO ton_deposit_order(quote_idx,auth_hash,user_signature,order_signature,accepted_at,state,platform_signature,dispatch_hash,jetton_payment_key,failure_fee_cap_usd,failure_fee_hold_id,fee_broadcast_at) VALUES(?,?,?,?,?,'signed',?,?,?,?,?,?)", idx, r.AuthHash, f.UserSignature, f.OrderSignature, at, f.PlatformSignature, r.DispatchHash, chainassets.TONJettonPaymentKey(r.Sender, r.Jetton.PaymentHash), q.TONFailureFeeCapUSD, failureHold, at)

			e := f.Evidence
			var page struct {
				Transactions []map[string]any `json:"transactions"`
			}
			if err := json.Unmarshal(e.Dispatch, &page); err != nil {
				t.Fatal(err)
			}
			root := page.Transactions[0]
			_, _, next, err := r.PlatformDispatchStates(int64(root["now"].(float64)))
			if err != nil {
				t.Fatal(err)
			}
			storage, err := strconv.ParseInt(root["description"].(map[string]any)["storage_ph"].(map[string]any)["storage_fees_collected"].(string), 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			closing := r.RelayAttachedNano - 1 // Covers the W5 advance alone, not the full signed Jetton attachment.
			if ordinary {
				closing++
			}
			modelSkippedRelay(root, closing, fee, next)
			e.Dispatch, _ = json.Marshal(page)
			history := &tonDepositHistory{hash: r.DispatchHash, evidence: e, audit: chainassets.TONAuthorizationAudit{AuthHash: r.AuthHash, Status: chainassets.TONAuthorizationUnknown}}
			worker := deposit.NewTonExecution(sqlx.NewSqlConnFromDB(db), ledger.tx, ledger.accounts, history)
			step := func() {
				t.Helper()
				if _, err := worker.Step(ctx, idx, deposit.TonBudget{}, nil); err != nil {
					t.Fatal(err)
				}
			}
			review := func() error {
				return worker.ResolveDepositGas(ctx, idx, r.DispatchHash, deposit.TonGasOrdinaryFailure, "verified original non-platform cause")
			}
			check := func(state, available, held string) {
				t.Helper()
				var got string
				var a, h decimal.Decimal
				if err := db.QueryRow("SELECT state FROM merchant_order WHERE id=1").Scan(&got); err != nil || got != state {
					t.Fatal(got, err)
				}
				if err := db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&a, &h); err != nil || a.StringFixed(2) != available || h.StringFixed(2) != held {
					t.Fatal(a, h, err)
				}
				if ledgerCount(t, db, "merchant_payable") != 0 {
					t.Fatal("merchant credited for skipped relay")
				}
			}
			if mode == "shortfall" || combined {
				step()
				step()
				if combined {
					check("processing", "2.98", "7.02")
				} else {
					check("processing", "1.84", "8.16")
				}
				if err := review(); err == nil {
					t.Fatal("charged before payer non-use checkpoint")
				}
				history.audit = chainassets.TONAuthorizationAudit{AuthHash: r.AuthHash, Status: chainassets.TONAuthorizationUnused, Complete: true, MasterSeqno: 42, ShardRoot: auditRoot, ShardTime: q.TON.ValidUntil + 1}
				step()
			} else {
				// Upgrade an unsettled business 83 final failure: checkout and change hold already released.
				mustExec(t, db, "UPDATE ton_deposit_order SET state='failed',execution_failed=1,actual_fee_nano=?,platform_storage_nano=?,failure_audit_seqno=42,failure_audit_shard=?", fee, storage, auditRoot)
				mustExec(t, db, "UPDATE merchant_order SET state='open' WHERE id=1")
				if err := ledger.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
					_, err := ledger.accounts.Release(ctx, tx, changeHold, accounts.HoldNotExecuted)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				history.evidence.Block = nil
				if err := review(); err == nil {
					t.Fatal("charged legacy order without final receipt")
				}
				check("open", "5.57", "4.43")
				history.evidence = e
			}
			err = review()
			wantOutcome, wantCharge := deposit.TonGasPlatformFault, "0.00"
			if ordinary {
				if err != nil {
					t.Fatal(err)
				}
				wantOutcome = deposit.TonGasOrdinaryFailure
				if combined {
					wantCharge = "0.25"
					check("open", "9.75", "0.00")
				} else {
					wantCharge = "0.51"
					check("open", "9.49", "0.00")
				}
			} else {
				if err == nil {
					t.Fatal("overrode proven platform cause")
				}
				check("open", "10.00", "0.00")
			}
			row, err := worker.Step(ctx, idx, deposit.TonBudget{}, nil)
			if err != nil || row.State != deposit.TonFailed || row.FailureFeeOutcome != wantOutcome || !row.FailureFeeChargedUsd.Valid || row.FailureFeeChargedUsd.Decimal.StringFixed(2) != wantCharge || row.CreditVoucherId.Valid || row.ReceiveHash.Valid || !row.FailurePlatformShortfall.Valid || (row.FailurePlatformShortfall.Int64 == 1) != !ordinary {
				t.Fatal("final failed relay settlement", err, row)
			}
			assertLedgerBalanced(t, db)
		})
	}
}
