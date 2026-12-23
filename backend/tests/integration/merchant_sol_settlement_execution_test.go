//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
	transfers "github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func requestSettlement(t *testing.T, ctx context.Context, db *sql.DB, ledger *ledgerFixture, s *bo.Service, chain *chainassets.Service) (string, string, bo.SolSettlement) {
	t.Helper()
	seedSettlementPayable(t, ctx, db, ledger, s, chainassets.SolanaDevnetSOL, settlementWallet)
	return submitSettlement(t, ctx, s, chain, bo.SettlementConsent{FeePolicy: bo.SolSettlementGasPolicy})
}

func seedSettlementPayable(t *testing.T, ctx context.Context, db *sql.DB, ledger *ledgerFixture, s *bo.Service, asset, recipient string) {
	t.Helper()
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	if _, err := ledger.post(funding(1, 1, "15.00")); err != nil {
		t.Fatal(err)
	}
	const amount = "12.50"
	order, err := s.CreateOrder(ctx, bo.OrderInput{OrderNo: "book", Title: "Book", AmountUSD: amount, ValidMinutes: 15, Methods: []string{bo.OrderBalance}}, transfers.Config{WebURL: "https://shop.example/"})
	if err != nil {
		t.Fatal(err)
	}
	orderIdx, err := s.Idx(bo.OrderRealm, order.Id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.PayBalance(ctx, user.Actor{UserID: 1, AuthVersion: 1}, order.ShareToken, orderIdx, amount); err != nil {
		t.Fatal(err)
	}
	network := chainassets.SolanaDevnet
	if chainassets.IsTONWithdrawalAsset(asset) {
		network = chainassets.TONTestnet
	} else if chainassets.IsNileWithdrawalAsset(asset) {
		network = chainassets.TRONNile
	} else if chainassets.IsBaseWithdrawalAsset(asset) {
		network = chainassets.BaseSepolia
	}
	mustExec(t, db, `INSERT INTO merchant_settlement_address(merchant_id,version,network,asset_id,address,state)
 VALUES(1,1,?,?,?,'approved')`, network, asset, recipient)
}

func submitSettlement(t *testing.T, ctx context.Context, s *bo.Service, chain *chainassets.Service, consent bo.SettlementConsent) (string, string, bo.SolSettlement) {
	t.Helper()
	return submitSettlementWithKey(t, ctx, s, chain, consent, "")
}

type settlementNetwork interface {
	bo.SolSettlementQuoter
	bo.SettlementPreflight
}

func submitSettlementWithKey(t *testing.T, ctx context.Context, s *bo.Service, chain settlementNetwork, consent bo.SettlementConsent, publicKey string) (string, string, bo.SolSettlement) {
	t.Helper()
	merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
	admin := bo.Actor{Realm: bo.Super}
	idx := func(kind bo.Realm, id int64) string {
		t.Helper()
		v, e := s.Idx(kind, id)
		if e != nil || v == "" {
			t.Fatal(kind, id, e)
		}
		return v
	}
	r, err := s.QuoteSettlement(ctx, merchant, chain, 1, "10.00", publicKey)
	if err != nil {
		t.Fatal("quote", err)
	}
	id := idx(bo.SolSettlementRealm, r.Id)
	if consent.FeePolicy == bo.TONUSDTSettlementGasPolicy && r.EstimatedFundingNano > 0 {
		consent.EstimatedFundingTON = decimal.New(r.EstimatedFundingNano, -9).String()
	}
	r, err = s.ApplySolSettlement(ctx, merchant, id, consent)
	if err != nil {
		t.Fatal(err)
	}
	q := idx(bo.SolSettlementQuoteRealm, r.AcceptedQuoteId.Int64)
	if _, err = s.ApproveSolSettlement(ctx, admin, chain, id, q, "verified settlement and funds"); err != nil {
		t.Fatal(err)
	}
	r, err = s.RequestSolPayout(ctx, admin, chain, id, q)
	if err != nil || r.State != bo.SettlementRequested {
		t.Fatal(r, err)
	}
	return id, q, r
}

func settlementBalances(t *testing.T, db *sql.DB, balance, held string, vouchers, fees int) {
	t.Helper()
	var ok bool
	err := db.QueryRow(`SELECT balance_usd=? AND settlement_held_usd=? AND refund_held_usd=0 AND
 (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_sol_settlement')=? AND
 (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_sol_settlement_fee')=? AND
 (SELECT COUNT(*) FROM merchant_order WHERE state='paid')=1 FROM merchant_payable WHERE merchant_id=1`, balance, held, vouchers, fees).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("expected payable %s held %s principal vouchers %d fee vouchers %d: %v", balance, held, vouchers, fees, err)
	}
}

func TestMerchantSolSettlementExecution(t *testing.T) {
	for _, scenario := range []string{"ordinary", "platform", "reprice", "stop", "release", "expiry"} {
		t.Run(scenario, func(t *testing.T) {
			pub, key, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Fatal(err)
			}
			treasury := base58.Encode(pub)
			ctx, db, ledger, s, _ := settlementTreasuryFixture(t, "p_"+scenario, true, treasury, chainassets.SolanaDevnetSOL)
			reviewer := reviewAdmin(t, db, s, testRun.Name("redis", "p_"+scenario))
			chain, node := refundRPC(t, chainassets.DepositPreview{AssetID: chainassets.SolanaDevnetSOL, FeePayer: treasury, WalletAddress: settlementWallet, Recipient: settlementWallet})
			if scenario == "reprice" {
				node.fee.Store(5000)
			}
			id, q, r := requestSettlement(t, ctx, db, ledger, s, chain)
			node.principal.Store(r.NetLamports)
			node.fee.Store(5000)
			exec := s.SolSettlements()
			if _, err = exec.Sign(ctx, chain, id, q, "", key, 4999); err == nil {
				t.Fatal("operator limit ignored")
			}
			if _, err = exec.Sign(ctx, chain, id, "", "", key, 5000); err == nil {
				t.Fatal("missing quote")
			}
			r, err = exec.Sign(ctx, chain, id, q, "", key, 5000)
			if err != nil || r.State != bo.SettlementPaying {
				t.Fatal(r.State, err)
			}
			sig := r.PayoutSignature
			followup := paymentreview.Assignment{Owner: "second shift", MissingEvidence: "finalized inclusion", NextCheck: time.Now().Add(time.Hour)}
			if scenario == "ordinary" {
				rows, more, _, e := s.AdminExceptions(ctx, reviewer, bo.ExceptionPayouts, 1, true)
				if e != nil || more || len(rows) != 1 || rows[0].Idx != id || rows[0].Signature != sig || rows[0].AmountUSD != "10.00" || rows[0].MerchantIdx == "" {
					t.Fatal("pending signed settlement", rows, e)
				}
				if e = s.AssignException(ctx, reviewer, paymentreview.Settlement, id, sig, 0, followup); e != nil {
					t.Fatal(e)
				}
			}
			if replay, e := exec.Sign(ctx, chain, id, q, "", key, 5000); e != nil || sig == "" || replay.PayoutSignature != sig {
				t.Fatal("duplicate signature", e)
			}
			if _, e := exec.Advance(ctx, chain, id, sig, true); !errors.Is(e, chainreceipt.ErrUnconfirmed) || node.submits.Load() != 0 {
				t.Fatal("check broadcast", e)
			}
			if _, e := exec.Sign(ctx, chain, id, q, sig, key, 5000); e == nil {
				t.Fatal("replaced unconfirmed payment")
			}
			admin := bo.Actor{Realm: bo.Super}
			merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
			if _, e := s.RejectSolSettlement(ctx, admin, id, bo.SettlementReview{ExpectedState: r.State, QuoteIdx: q, PayoutSignature: sig, Reason: "cannot cancel signed work"}); e == nil {
				t.Fatal("cancelled signed work")
			}
			if _, e := s.RequoteSolSettlement(ctx, merchant, chain, id, q); e == nil {
				t.Fatal("repriced signed work")
			}
			settlementBalances(t, db, "12.50", "10", 0, 0)
			balance, charged, fees := "2.52", "9.98", 0
			if scenario == "expiry" {
				node.expired.Store(true)
				node.gap.Store(true)
				if _, e := exec.Advance(ctx, chain, id, sig, true); e == nil {
					t.Fatal("incomplete archive")
				}
				node.gap.Store(false)
				for range 16 {
					r, err = exec.Advance(ctx, chain, id, sig, true)
					if err != nil {
						t.Fatal(err)
					}
					if r.State == bo.SettlementRetryReady {
						break
					}
				}
				if r.State != bo.SettlementRetryReady || r.NetworkFeeLamports != 0 || r.UsedFeeLamports != 0 {
					t.Fatal("absence", r)
				}
				node.expired.Store(false)
			} else {
				node.failedSig.Store(sig)
				r, err = exec.Advance(ctx, chain, id, sig, false)
				if err != nil || r.State != bo.SettlementFeeReview || r.NetworkFeeLamports != 5000 || !r.ChargedUsd.IsZero() {
					t.Fatal("final failure", r, err)
				}
				settlementBalances(t, db, "12.50", "10", 0, 0)
				if _, e := exec.Sign(ctx, chain, id, q, sig, key, 5000); e == nil {
					t.Fatal("unassessed failure")
				}
				pending, more, e := s.AdminReviews(ctx, reviewer, bo.ReviewPending, bo.WorkSettlement, 1)
				if e != nil || more || len(pending) != 1 || pending[0].Idx != id || pending[0].Reference != sig || pending[0].State != bo.SettlementFeeReview || !pending[0].Held.Valid || pending[0].Held.Decimal.StringFixed(2) != "10.00" {
					t.Fatal("settlement fee review", pending, e)
				}
				d := bo.SolSettlementDecision{Operator: "test", Reason: "finalized failure with no delivery", Bearer: bo.SolFeeMerchant, Next: bo.SettlementRetryReady}
				if scenario == "stop" {
					d.Next = bo.SettlementFailed
				}
				if scenario == "platform" {
					d.Bearer = bo.SolFeePlatform
				}
				for range 2 {
					r, err = exec.Assess(ctx, id, sig, d)
					if err != nil || r.State != d.Next {
						t.Fatal("assess", r, err)
					}
				}
				checkBalanced(t, ctx, s, reviewer)
				history, more, e := s.AdminReviews(ctx, reviewer, bo.ReviewHistory, bo.WorkSettlement, 1)
				if e != nil || more || len(history) != 3 || history[0].Idx != id || history[0].Reference != sig || history[0].Action != bo.ReviewFeeDecision || history[0].After != d.Bearer ||
					history[0].OperatorName != d.Operator || history[0].ReviewReason != d.Reason || history[0].State != d.Next ||
					history[1].After != bo.SettlementRequested+" quote="+q || history[2].After != bo.SettlementApproved+" quote="+q ||
					history[2].OperatorName != string(bo.Super) || history[2].ReviewerIdx != "" {
					t.Fatal("fee decision and earlier approvals", history, e)
				}
				d.Reason = "changed evidence"
				if _, e := exec.Assess(ctx, id, sig, d); e == nil {
					t.Fatal("changed assessment")
				}
				if scenario == "stop" {
					settlementBalances(t, db, "12.49", "0", 0, 1)
					if !r.ClosedAt.Valid || r.ChargedUsd.StringFixed(2) != "0.01" {
						t.Fatal(r)
					}
					return
				}
				if scenario == "platform" {
					settlementBalances(t, db, "12.50", "10", 0, 0)
					if r.UsedFeeLamports != 0 {
						t.Fatal("charged platform waste")
					}
				} else {
					settlementBalances(t, db, "12.49", "9.99", 0, 1)
					balance, charged, fees = "2.51", "9.99", 1
					node.fee.Store(5001)
					if _, e := exec.Sign(ctx, chain, id, q, sig, key, 10000); e == nil {
						t.Fatal("reset allowance")
					}
					node.fee.Store(5000)
				}
			}
			if scenario == "release" {
				cmd := bo.SettlementReview{ExpectedState: bo.SettlementRetryReady, QuoteIdx: q, PayoutSignature: "obsolete", Reason: "stop after verified nonpayment"}
				if _, e := s.RejectSolSettlement(ctx, admin, id, cmd); e == nil {
					t.Fatal("released with stale signature")
				}
				cmd.PayoutSignature = sig
				for range 2 {
					closed, e := s.RejectSolSettlement(ctx, admin, id, cmd)
					if e != nil || closed.State != bo.SettlementFailed || !closed.ClosedAt.Valid || closed.PayoutSignature != sig {
						t.Fatal("release", closed, e)
					}
					settlementBalances(t, db, "12.49", "0", 0, 1)
				}
				return
			}
			previous := sig
			if scenario == "reprice" {
				if _, e := exec.Sign(ctx, chain, id, q, sig, key, 5000); e == nil {
					t.Fatal("exceeded cap")
				}
				draft, e := s.RequoteSolSettlement(ctx, merchant, chain, id, q)
				if e != nil || draft.NetLamports != 3325000 {
					t.Fatal("repriced original amount instead of remainder", draft, e)
				}
				q, e = s.Idx(bo.SolSettlementQuoteRealm, draft.AcceptedQuoteId.Int64)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = s.ConfirmSolSettlement(ctx, merchant, id, q, bo.SettlementConsent{FeePolicy: bo.SolSettlementGasPolicy}); e != nil {
					t.Fatal(e)
				}
				if _, e = s.ApproveSolSettlement(ctx, admin, chain, id, q, "new quote verified"); e != nil {
					t.Fatal(e)
				}
				if _, e = s.RequestSolPayout(ctx, admin, chain, id, q); e != nil {
					t.Fatal(e)
				}
				node.principal.Store(draft.NetLamports)
				previous = ""
				balance, charged = "2.50", "10.00"
			}
			node.block.Store(refundBlock{refundHash(1100), 1100, 850})
			r, err = exec.Sign(ctx, chain, id, q, previous, key, 5000)
			if err != nil || sig == r.PayoutSignature {
				t.Fatal("replacement", r, err)
			}
			if scenario == "ordinary" {
				if e := s.AssignException(ctx, reviewer, paymentreview.Settlement, id, sig, 1, followup); e == nil {
					t.Fatal("stale handoff followed retry")
				}
				rows, _, _, e := s.AdminExceptions(ctx, reviewer, bo.ExceptionPayouts, 1, true)
				if e != nil || len(rows) != 1 || rows[0].Signature != r.PayoutSignature || rows[0].Revision != 0 || rows[0].Owner != "" {
					t.Fatal("retry inherited previous assignment", rows, e)
				}
			}
			if _, e := exec.Advance(ctx, chain, id, sig, false); e == nil {
				t.Fatal("stale signature")
			}
			if scenario == "ordinary" || scenario == "reprice" {
				history, _, e := s.AdminReviews(ctx, reviewer, bo.ReviewHistory, bo.WorkSettlement, 1)
				if e != nil {
					t.Fatal(e)
				}
				var matches int
				for _, row := range history {
					if row.Action == bo.ReviewFeeDecision && row.Reference == sig && row.State == bo.SettlementPaying {
						matches++
					}
				}
				if matches != 1 {
					t.Fatal("retry obscured original fee decision", history)
				}
			}
			sig = r.PayoutSignature
			if _, e := exec.Advance(ctx, chain, id, sig, false); !errors.Is(e, chainsend.ErrOutcomeUnknown) {
				t.Fatal(e)
			}
			mustExec(t, db, "ALTER TABLE merchant_sol_settlement ADD CONSTRAINT reject_settled CHECK (state<>'settled')")
			if _, e := exec.Advance(ctx, chain, id, sig, false); e == nil || !strings.Contains(e.Error(), "reject_settled") {
				t.Fatal("missing settlement rollback", e)
			}
			if fees == 1 {
				settlementBalances(t, db, "12.49", "9.99", 0, 1)
			} else {
				settlementBalances(t, db, "12.50", "10", 0, 0)
			}
			mustExec(t, db, "ALTER TABLE merchant_sol_settlement DROP CHECK reject_settled")
			reopened, e := bo.NewDevnetSolSettlements(db, strings.Repeat("i", 32))
			if e != nil {
				t.Fatal(e)
			}
			receipts := chainreceipt.New(sqlx.NewSqlConnFromDB(db), transaction.New(db), chain)
			worker, e := chainsend.NewSolanaRecovery(db, chain, receipts, chainsend.SolanaRecoveryConfig{Sender: treasury, RecoveryPolicy: chainsend.DefaultRecoveryPolicy()})
			if e != nil {
				t.Fatal(e)
			}
			worker.WithMerchantSettlement(reopened)
			if worked, e := worker.RunOne(ctx); e != nil || !worked {
				t.Fatal("recovery", worked, e)
			}
			for range 2 {
				done, e := reopened.Advance(ctx, chain, id, sig, false)
				if e != nil || done.State != bo.SettlementSettled || done.ChargedUsd.StringFixed(2) != charged || !done.ClosedAt.Valid || node.submits.Load() != 1 {
					t.Fatal("replay", done, e)
				}
				settlementBalances(t, db, balance, "0", 1, fees)
				checkBalanced(t, ctx, s, reviewer)
				lines, more, e := s.AdminReconciliationEvidence(ctx, reviewer, bo.ReconcileSettlement, id, 1)
				if e != nil || more || len(lines) != 2*(fees+1) {
					t.Fatal("expected both sides of each settlement voucher", lines, e)
				}
				statement, err := s.OwnMerchantStatement(ctx, merchant, bo.StatementFilter{Mode: bo.StatementPage, View: bo.StatementSettlement, Page: 1, SettlementIdx: id})
				if err != nil {
					t.Fatal(err)
				}
				total, held := done.ChargedUsd, decimal.Zero
				kinds := map[string]int{}
				for _, entry := range statement.Items {
					total = total.Add(entry.Payable)
					held = held.Add(entry.SettlementHeld)
					kinds[entry.Kind]++
				}
				if !total.IsZero() || !held.IsZero() || kinds[bo.StatementSettlementHold] != 1 || kinds[bo.StatementSettlementFee] != fees || kinds[bo.StatementSettlementDebit] != 1 {
					t.Fatal("settlement statement", charged, fees, statement.Items)
				}
			}
		})
	}
}

func TestMerchantSolSettlementDevnet(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_SOL_SETTLEMENT_DEVNET") != "1" {
		t.Skip("explicit dedicated Devnet test only")
	}
	raw, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_SOL_SETTLEMENT_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	var key ed25519.PrivateKey
	if json.Unmarshal(raw, &key) != nil || len(key) != ed25519.PrivateKeySize || base58.Encode(key.Public().(ed25519.PublicKey)) != settlementTreasury {
		t.Fatal("dedicated Devnet treasury required")
	}
	defer clear(key)
	ctx, db, ledger, s, _ := settlementFixture(t, "sol_live", true)
	chain := refundPricing(t, "https://api.devnet.solana.com", settlementTreasury, settlementWallet, "5000")
	id, q, r := requestSettlement(t, ctx, db, ledger, s, chain)
	if r.NetLamports != 1995000 || r.FeeCapLamports != 5000 || r.Recipient != settlementWallet {
		t.Fatal("unexpected Devnet terms", r)
	}
	exec := s.SolSettlements()
	r, err = exec.Sign(ctx, chain, id, q, "", key, 5000)
	if err != nil {
		t.Fatal(err)
	}
	sig := r.PayoutSignature
	t.Logf("Devnet original signature=%s net_lamports=%d", sig, r.NetLamports)
	for range 45 {
		r, err = exec.Advance(ctx, chain, id, sig, false)
		if err == nil && r.State != bo.SettlementPaying {
			break
		}
		if err != nil && !errors.Is(err, chainreceipt.ErrUnconfirmed) && !errors.Is(err, chainsend.ErrOutcomeUnknown) {
			t.Log("original signature check", err)
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil || r.State != bo.SettlementSettled || r.UsedFeeLamports != 5000 || r.NetworkFeeLamports != 5000 || r.ChargedUsd.StringFixed(2) != "10.00" {
		t.Fatal(r, err)
	}
	if again, e := exec.Advance(ctx, chain, id, sig, false); e != nil || again.PayoutSignature != sig || again.State != bo.SettlementSettled {
		t.Fatal("replay", e)
	}
	settlementBalances(t, db, "2.50", "0", 1, 0)
	var slot int64
	if err = db.QueryRow("SELECT slot FROM chain_observed_transaction WHERE signature=?", sig).Scan(&slot); err != nil {
		t.Fatal(err)
	}
	t.Logf("slot=%d fee=%d charged_usd=%s", slot, r.NetworkFeeLamports, r.ChargedUsd.StringFixed(2))
}
