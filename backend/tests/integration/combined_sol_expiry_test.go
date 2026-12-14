//go:build integration

package integration

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type combinedArchive struct {
	obs chainassets.SolDepositObservation
	gap bool
}

func (a *combinedArchive) ObserveSolDeposit(context.Context, []byte, chainassets.SolDepositTerms) (chainassets.SolDepositObservation, error) {
	return a.obs, nil
}
func (a *combinedArchive) ScanCombinedSolExpiry(_ context.Context, sig, hash string, start, valid int64, p chainassets.SolExpiryScan) (chainassets.SolExpiryScan, error) {
	if a.gap {
		return p, errors.New("archive missing page")
	}
	if p.StartSlot == 0 {
		return chainassets.SolExpiryScan{Signature: sig, StartHash: hash, StartSlot: start, StartHeight: 350, LastValidHeight: valid, CheckedSlot: start + 12, CheckedHash: hash, CheckedHeight: 362}, nil
	}
	if p.CheckedHeight != 362 {
		return p, errors.New("wrong resumed page")
	}
	p.CheckedHeight, p.CheckedSlot, p.InvalidAtSlot = valid+1, start+151, start+152
	return p, nil
}

func TestCombinedSolExpiryRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, asset string
		late        bool
	}{
		{"absence", chainassets.SolanaDevnetSOL, false},
		{"legacy", chainassets.SolanaDevnetSOL, true},
		{"usdc", chainassets.SolanaDevnetUSDC, false},
		{"late", chainassets.SolanaDevnetUSDC, true},
		{"usdt", merchantTestUSDT, false},
		{"usdt_late", merchantTestUSDT, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withMerchantSolFixture(t, false, false, tc.asset, "_"+tc.name, func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
				q := f.acceptCombined(t, ctx)
				conn := sqlx.NewSqlConnFromDB(f.db)
				pmt, err := q.MerchantSolPayment()
				if err != nil {
					t.Fatal(err)
				}
				w, err := deposit.NewSolExecution(conn, f.chain, q.QuoteIdx, pmt.Terms, f.sponsor)
				if err != nil {
					t.Fatal(err)
				}
				signed, err := w.Step(ctx)
				if err != nil || signed.ExecutionState != deposit.SolSigned {
					t.Fatal("sponsor", err)
				}
				archive := &combinedArchive{}
				step := func(slot int64) (string, error) {
					r, e := deposit.CheckCombinedSolExpiry(ctx, conn, f.tx, archive, q.QuoteIdx, q.MerchantOrderIdx, slot)
					if r == nil {
						return "", e
					}
					return r.ExecutionState, e
				}
				pending := deposit.SolSigned
				if tc.late {
					pending = deposit.SolReview
					mustExec(t, f.db, "UPDATE sol_deposit_order SET execution_state='review' WHERE quote_idx=?", q.QuoteIdx)
				}
				if tc.late && tc.asset == chainassets.SolanaDevnetSOL {
					mustExec(t, f.db, "UPDATE deposit_quote_confirmation SET snapshot_json=JSON_REMOVE(snapshot_json,'$.SolBlockhashSlot') WHERE quote_idx=?", q.QuoteIdx)
					if _, err = step(0); err == nil {
						t.Fatal("legacy scan without a verified anchor")
					}
				} else if _, err = step(1001); err == nil {
					t.Fatal("overrode original blockhash slot")
				}
				archive.obs.Seen = true
				if _, err = step(1000); err == nil {
					t.Fatal("accepted absence while original signature visible")
				}
				archive.obs.Seen = false
				if state, e := step(1000); e != nil || state != pending {
					t.Fatal("first page", state, e)
				}
				archive.gap = true
				if _, err = step(0); err == nil {
					t.Fatal("incomplete history released money")
				}
				settle := func() error { return deposit.SettleMerchantSol(ctx, f.tx, f.ledger, q.QuoteIdx, q.MerchantOrderIdx) }
				if err = settle(); !errors.Is(err, deposit.ErrSolNotFinalized) {
					t.Fatal("settled partial scan", err)
				}
				check := func(available, held, state, merchant string) {
					t.Helper()
					var ok bool
					e := f.db.QueryRow(`SELECT a.balance=? AND a.held_balance=? AND m.state=? AND
                      (SELECT COALESCE(SUM(balance_usd),0) FROM merchant_payable)=? FROM user_account a,merchant_order m
                      WHERE a.user_id=1 AND a.kind='usd_balance' AND m.share_token=?`, available, held, state, merchant, combinedTestToken).Scan(&ok)
					if e != nil || !ok {
						t.Fatal("order and balances", available, held, state, merchant, e)
					}
				}
				check("0.98", "0.02", "processing", "0")
				archive.gap = false
				if !tc.late {
					mustExec(t, f.db, `INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
                        VALUES(?,?,1050,?,'10000',?,'{}')`, chainassets.SolanaDevnet, signed.TxSignature.String, q.FeePayer, strings.Repeat("a", 64))
					if _, e := step(0); e == nil {
						t.Fatal("expired despite local receipt")
					}
					check("0.98", "0.02", "processing", "0")
					mustExec(t, f.db, "DELETE FROM chain_observed_transaction WHERE network=? AND signature=?", chainassets.SolanaDevnet, signed.TxSignature.String)
				}
				expected := deposit.SolExpiredUnpaid
				if tc.late {
					archive.obs = chainassets.SolDepositObservation{Seen: true, Finalized: true, Slot: 1040, Fee: 10000}
					expected = deposit.SolFinalized
				}
				if state, e := step(0); e != nil || state != expected {
					t.Fatal("resume or process late receipt", state, e)
				}
				if !tc.late {
					// A terminal label alone cannot release funds if its evidence is incomplete.
					var original string
					if e := f.db.QueryRow("SELECT expiry_scan_json FROM merchant_combined_sol_quote WHERE quote_idx=?", q.QuoteIdx).Scan(&original); e != nil {
						t.Fatal(e)
					}
					mustExec(t, f.db, "UPDATE merchant_combined_sol_quote SET expiry_scan_json=JSON_SET(expiry_scan_json,'$.CheckedHeight',450) WHERE quote_idx=?", q.QuoteIdx)
					if err = settle(); err == nil {
						t.Fatal("released against incomplete checkpoint")
					}
					check("0.98", "0.02", "processing", "0")
					mustExec(t, f.db, "UPDATE merchant_combined_sol_quote SET expiry_scan_json=? WHERE quote_idx=?", original, q.QuoteIdx)
					// Recover from a process exit between the proof commit and ledger settlement.
					cfg, err := testenv.AdminConfig()
					if err != nil {
						t.Fatal(err)
					}
					if err = f.db.QueryRow("SELECT DATABASE()").Scan(&cfg.DBName); err != nil {
						t.Fatal(err)
					}
					cmd := exec.CommandContext(ctx, "go", "run", "./tools/sol_deposit_devnet", "-check-expiry", "-quote", q.QuoteIdx, "-merchant-order", q.MerchantOrderIdx)
					cmd.Dir = "../.."
					cmd.Env = append(os.Environ(), "DEXWALLET_MYSQL_DSN="+cfg.FormatDSN())
					out, err := cmd.CombinedOutput()
					if err != nil || !strings.Contains(string(out), "state=expired_unpaid") || !strings.Contains(string(out), "settled=true") {
						t.Fatalf("keyless expiry recovery: %v %s", err, out)
					}
					check("1.00", "0", "open", "0")
				}
				for range 2 {
					if err = settle(); err != nil {
						t.Fatal(err)
					}
				}
				if tc.late {
					check("0.99", "0", "paid", "0.03")
				} else {
					check("1.00", "0", "open", "0")
					var ok bool
					e := f.db.QueryRow("SELECT tx_signature=? AND failure_fee_outcome='not_executed' AND failure_fee_charged_usd=0 FROM sol_deposit_order WHERE quote_idx=?", signed.TxSignature.String, q.QuoteIdx).Scan(&ok)
					if e != nil || !ok {
						t.Fatal("expiry fee or original signature", e)
					}
					if r, e := w.Step(ctx); e != nil || r.ExecutionState != deposit.SolExpiredUnpaid {
						t.Fatal("signing worker reopened expired wire", e)
					}
				}
			})
		})
	}
}
