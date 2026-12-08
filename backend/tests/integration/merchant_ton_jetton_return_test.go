//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/go-sql-driver/mysql"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/tvm/cell"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type jettonReturnReplay struct {
	changeTestNode
}

func (n *jettonReturnReplay) CheckMerchantReturn(_ context.Context, q chainassets.DepositPreview, due int64, _ chainassets.TONDepositFeeConfig, _ *chainassets.TONMerchantReturn) (chainassets.TONMerchantReturn, error) {
	n.lastBudget = q.TONChangeBudget
	if due != n.plan.JettonAtoms || decimal.RequireFromString(q.TONChangeBudget).LessThan(decimal.New(2878211+105340, -9)) {
		return n.plan, errors.New("full token return exceeds remaining budget")
	}
	return n.plan, nil
}

func (n *jettonReturnReplay) ReadTONJettonWithdrawalEvidence(context.Context, string, string) (chainassets.TONEvidence, error) {
	return n.evidence, nil
}
func (n *jettonReturnReplay) ReadTONJettonWalletHistory(context.Context, string, uint64, uint64, int64) (*chainassets.TONJettonWalletHistory, error) {
	return nil, errors.New("unexpected token wallet history gap")
}

func TestMerchantJettonReturnRecovery(t *testing.T) {
	var f struct {
		Original            chainassets.DepositPreview
		Plan                chainassets.TONMerchantReturn
		BodyHash, Signature string
		Evidence            chainassets.TONEvidence
	}
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/ton-merchant-usdt-return.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	q, p := f.Original, f.Plan
	_, hash, _, err := p.Signed(q, nil, f.Signature)
	if err != nil || hash != f.BodyHash {
		t.Fatal("original return signature", err)
	}
	wrong := p
	wrong.JettonAtoms++
	if _, _, _, err = wrong.Signed(q, nil, f.Signature); err == nil {
		t.Fatal("accepted another return amount")
	}
	for _, mode := range []string{"received", "prior_fee", "skipped", "platform_shortfall"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			ledger := newLedger(t, "jret_"+mode)
			db := ledger.db
			seedBaseMerchant(t, db)
			voucher, err := ledger.post(funding(1, 1, "10.00"))
			if err != nil {
				t.Fatal(err)
			}
			cap := decimal.RequireFromString(q.TONChangeCapUSD)
			var hold int64
			err = ledger.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
				var e error
				hold, e = ledger.accounts.Hold(ctx, tx, account.HoldRequest{UserID: 1, BusinessType: account.BusinessTONMerchantChange, BusinessID: 1, Amount: cap})
				return e
			})
			if err != nil {
				t.Fatal(err)
			}
			snap, _ := json.Marshal(q)
			idx := q.QuoteIdx
			// Restore the boundary after the verified main payment and before the return receipt.
			mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)", idx, snap, time.UnixMilli(q.ExpiresAt), time.UnixMilli(q.QuotedAt))
			mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at,ton_quote_idx) VALUES(1,'order','Shop','Book',12.50,15,'chain',?,'https://example.test','paid',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE,?)`, strings.Repeat("b", 32), idx)
			mustExec(t, db, `INSERT INTO merchant_ton_fee_quote(quote_idx,order_id,payer_id,snapshot_json,reserved_at,accepted_at,expires_at,change_due_usdt,change_hold_id) VALUES(?,1,1,?,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE,?,?)`, idx, snap, decimal.New(p.JettonAtoms, -6), hold)
			mustExec(t, db, `INSERT INTO ton_deposit_order(quote_idx,auth_hash,user_signature,order_signature,accepted_at,state,platform_signature,dispatch_hash,receive_hash,actual_fee_nano,credit_voucher_id,credited_usd) VALUES(?,'a','u','o',UTC_TIMESTAMP(3),'credited','p','d','r',1,?,12.50)`, idx, voucher)
			used := int64(0)
			if mode == "prior_fee" {
				used = 20000
			}
			mustExec(t, db, `INSERT INTO merchant_ton_change(quote_idx,seqno,valid_until,sent_nano,sent_jetton_atoms,platform_signature,body_hash,broadcast_at,used_failure_nano) VALUES(?,?,?,?,?,?,?,UTC_TIMESTAMP(3),?)`, idx, p.Seqno, p.ValidUntil, p.SentNano, p.JettonAtoms, f.Signature, hash, used)
			node := &jettonReturnReplay{changeTestNode{plan: p, evidence: f.Evidence}}
			worker := deposit.NewTonExecution(sqlx.NewSqlConnFromDB(db), ledger.tx, ledger.accounts, nil)
			bounds := deposit.TonBudget{Sender: q.WalletAddress, Recipient: q.Recipient, MaxFeeNano: 4000000, MaxJettonAtoms: p.JettonAtoms}
			step := func() error {
				_, err := worker.StepMerchantReturn(ctx, node, idx, chainassets.TONDepositFeeConfig{}, bounds, ed25519.PrivateKey(nil))
				return err
			}
			if mode == "skipped" || mode == "platform_shortfall" {
				var page struct {
					Transactions []struct {
						In struct {
							Content struct{ Body string } `json:"message_content"`
						} `json:"in_msg"`
					}
				}
				if err := json.Unmarshal(f.Evidence.Dispatch, &page); err != nil {
					t.Fatal(err)
				}
				b, err := base64.StdEncoding.DecodeString(page.Transactions[0].In.Content.Body)
				if err != nil {
					t.Fatal(err)
				}
				node.body, err = cell.FromBOC(b)
				if err != nil {
					t.Fatal(err)
				}
				// Use the public W5 body with a simulated finalized skip, without sending anything.
				node.evidence = node.receipt(t, q, true, 310000, mode == "platform_shortfall")
				node.evidence.Dispatch, node.evidence.Parent = node.evidence.Parent, nil
				if err := step(); err != nil {
					t.Fatal(err)
				}
				decision := deposit.TonGasOrdinaryFailure
				expectUsed := int64(310000 - 10)
				if mode == "platform_shortfall" {
					if err := worker.ResolveMerchantReturnGas(ctx, idx, hash, decision, "original platform shortfall"); err == nil {
						t.Fatal("platform shortage charged to payer")
					}
					decision = deposit.TonGasPlatformFault
					expectUsed = 0
				}
				for range 2 {
					if err := worker.ResolveMerchantReturnGas(ctx, idx, hash, decision, "verified fixture non-delivery"); err != nil {
						t.Fatal(err)
					}
				}
				var state string
				var incurred int64
				if err := db.QueryRow("SELECT failure_state,used_failure_nano FROM merchant_ton_change WHERE quote_idx=?", idx).Scan(&state, &incurred); err != nil || state != "retry_ready" || incurred != expectUsed {
					t.Fatal(state, incurred, err)
				}
				if err := step(); err == nil {
					t.Fatal("retry unexpectedly sent")
				}
				want := decimal.RequireFromString(q.TONChangeBudget).Sub(decimal.New(incurred, -9)).String()
				if node.lastBudget != want {
					t.Fatal("retry did not share original budget", node.lastBudget, want)
				}
				return
			}
			node.evidence.Trace = nil
			if err := step(); !errors.Is(err, chainreceipt.ErrUnconfirmed) {
				t.Fatal("partial trace", err)
			}
			node.evidence = f.Evidence
			for range 2 {
				if err := step(); err != nil {
					t.Fatal(err)
				}
			}
			var received, fee, storage int64
			var native sql.NullInt64
			var charged, held, available decimal.Decimal
			var tx string
			if err := db.QueryRow("SELECT sent_jetton_atoms,recipient_gain_nano,fee_nano,funding_nano,charged_usd,receive_hash FROM merchant_ton_change WHERE quote_idx=?", idx).Scan(&received, &native, &fee, &storage, &charged, &tx); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&available, &held); err != nil {
				t.Fatal(err)
			}
			want := decimal.RequireFromString("3.72")
			if mode == "prior_fee" {
				want = cap
			}
			if received != 4 || native.Valid || fee != 2878211 || storage != 105340 || !charged.Equal(want) || !held.IsZero() || !available.Equal(decimal.NewFromInt(10).Sub(want)) || tx != "5f6d7c51e7e0988352022006a55cda0e10ed9916615dfc4ac5826eddf50053b8" || node.sends != 0 {
				t.Fatal("incorrect final return", received, native, fee, storage, charged, held, available, tx, node.sends)
			}
			assertLedgerBalanced(t, db)
			if mode == "received" {
				down, err := os.ReadFile("../../manifest/sql/diff/business/000083_ton_merchant_jetton_return.down.sql")
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec(string(down))
				var constraint *mysql.MySQLError
				if !errors.As(err, &constraint) || constraint.Number != 3819 {
					t.Fatal("downgrade must retain recorded Jetton return", err)
				}
			}
		})
	}
}
