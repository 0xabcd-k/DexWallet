//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func approvedMove(t *testing.T, ctx context.Context, name string, db *sql.DB, s *bo.Service, chain bo.MoveEstimator, req bo.MoveRequest, wallets []bo.TreasuryAddress) (bo.Actor, string, bo.TreasuryMove) {
	t.Helper()
	ns := testRun.Name("redis", name)
	owner := reviewAdmin(t, db, s, ns)
	mustExec(t, db, "INSERT INTO admin_user(email,password_hash,must_change_password) VALUES('checker@example.test','unused',0)")
	if e := testRun.Record("redis", ns+":backoffice:account:admin:2"); e != nil {
		t.Fatal(e)
	}
	reviewer := bo.Actor{Realm: bo.Admin, ID: 2, Version: 1}
	r, e := s.ApplyTreasuryMove(ctx, owner, req, wallets, chain)
	if e != nil {
		t.Fatal("apply", e)
	}
	idx, e := s.Idx(bo.TreasuryMoveRealm, r.Id)
	if e != nil {
		t.Fatal(e)
	}
	d := bo.MoveDecision{Idx: idx, ExpectedState: bo.MovePending, Decision: bo.MoveApprove, Reason: "verified testnet routes and caps"}
	r, e = s.ReviewTreasuryMove(ctx, reviewer, d, wallets, chain)
	if e != nil || r.State != bo.MoveApproved {
		t.Fatal("review", e)
	}
	return owner, idx, r
}

func checkInternalReceipt(t *testing.T, ctx context.Context, s *bo.Service, actor bo.Actor, atoms string) {
	t.Helper()
	report, err := s.AdminReceiptReconciliation(ctx, actor, bo.ReconcileAll, 1)
	if err != nil || report.IssueCount != 0 || report.Count != 1 || len(report.Items) != 1 || len(report.Totals) != 1 ||
		report.Totals[0].Internal.String() != atoms || !report.Totals[0].External.Received.IsZero() {
		t.Fatal("internal receipt classification", report, err)
	}
	line := report.Items[0]
	rows, _, snapshot, err := s.AdminExceptionsByEvent(ctx, actor, bo.ExceptionReceipts, 1, false, line.EventIdx)
	if err != nil || len(rows) != 0 || len(snapshot.Liabilities) != 0 || line.CanReview {
		t.Fatal("platform transfer exposed as pending receipt", line.Source, line.CanReview, len(rows), snapshot.Liabilities, err)
	}
}

func TestTreasuryExecution(t *testing.T) {
	for _, tc := range []struct {
		name, asset    string
		failed, create bool
	}{
		{"native", chainassets.SolanaDevnetSOL, false, false}, {"failed", chainassets.SolanaDevnetSOL, true, false},
		{"funded", chainassets.SolanaDevnetUSDC, false, true}, {"usdc", chainassets.SolanaDevnetUSDC, false, true}, {"usdt", merchantTestUSDT, false, false}, {"tokenfail", merchantTestUSDT, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			public, key, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Fatal(err)
			}
			sender := base58.Encode(public)
			name := "move_" + tc.name
			ctx, db, _, s, _ := settlementTreasuryFixture(t, name, false, sender, tc.asset)
			chain, node := refundRPC(t, chainassets.DepositPreview{AssetID: tc.asset, FeePayer: sender, WalletAddress: settlementWallet, Recipient: settlementWallet})
			node.fee.Store(5000)
			node.missingATA.Store(tc.create)
			if tc.create {
				node.funding.Store(2039280)
			}
			wallets := []bo.TreasuryAddress{{Address: sender, Role: bo.WalletCollection}, {Address: settlementWallet, Role: bo.WalletWithdrawal}}
			req := bo.MoveRequest{RequestKey: strings.Repeat("a", 64), Purpose: bo.MoveSweep, Sender: sender, Recipient: settlementWallet, AssetID: tc.asset, Quantity: "0.1", Reason: "pool fixture"}
			if tc.asset == chainassets.SolanaDevnetSOL {
				req.Quantity = "0.0001"
			} else {
				req.Purpose = bo.MoveRebalance
				wallets[0].Role = bo.WalletSettlement
			}
			conn := sqlx.NewSqlConnFromDB(db)
			attrib := chainreceipt.NewAttribution(conn, chain.Catalog())
			if e := attrib.Register(ctx, chainassets.SolanaDevnet, settlementWallet, chainreceipt.SingleUseAddress); e != nil {
				t.Fatal(e)
			}
			// Even a configured (unregistered) source with exact matching terms
			// must not cause an internal move to be attributed to a customer.
			if _, e := attrib.Open(ctx, chainreceipt.ReceiveTerms{Key: "unrelated", Network: chainassets.SolanaDevnet, AssetID: tc.asset, Payer: sender, Atoms: "100000", Purpose: chainreceipt.ReceiveDeposit, BeneficiaryID: 1, ExpiresAt: time.Now().Unix() + 600}); e != nil {
				t.Fatal(e)
			}
			// Issue before this second so that the simulated finalized transaction
			// falls inside the collection window regardless of wall clock timing.
			mustExec(t, db, "UPDATE chain_receive_request SET opens_at=UNIX_TIMESTAMP()-10 WHERE request_key='unrelated'")
			vouchers := ledgerCount(t, db, "ledger_voucher")
			actor, idx, approved := approvedMove(t, ctx, name, db, s, chain, req, wallets)
			exec := s.SolMoves()
			funding := approved.FundingLamports
			if _, e := exec.Sign(ctx, chain, wallets, idx, key, 4999, funding); e == nil {
				t.Fatal("gas cap bypassed")
			}
			if _, e := exec.Sign(ctx, chain, nil, idx, key, 5000, funding); e == nil {
				t.Fatal("removed target")
			}
			if tc.create {
				if funding == 0 {
					t.Fatal("missing account reserve")
				}
				if _, e := exec.Sign(ctx, chain, wallets, idx, key, 5000, funding-1); e == nil {
					t.Fatal("reserve cap bypassed")
				}
			}
			node.fee.Store(5001)
			if _, e := exec.Sign(ctx, chain, wallets, idx, key, 5100, funding); e == nil {
				t.Fatal("stale approval")
			}
			node.fee.Store(5000)
			if tc.name == "native" {
				mustExec(t, db, "ALTER TABLE treasury_move ADD CONSTRAINT ck_test_bind CHECK (state<>'sending')")
				if _, e := exec.Sign(ctx, chain, wallets, idx, key, 5000, funding); e == nil || ledgerCount(t, db, "solana_payout") != 0 || node.submits.Load() != 0 {
					t.Fatal("payout escaped a failed request binding", e)
				}
				mustExec(t, db, "ALTER TABLE treasury_move DROP CHECK ck_test_bind")
			}
			r, e := exec.Sign(ctx, chain, wallets, idx, key, 5000, funding)
			if e != nil || r.State != bo.MoveSending || r.PayoutSignature == "" || node.submits.Load() != 0 {
				t.Fatal("sign", r.State, e)
			}
			sig := r.PayoutSignature
			if replay, e := exec.Sign(ctx, chain, wallets, idx, key, 5000, funding); e != nil || replay.PayoutSignature != sig {
				t.Fatal("re-signed", e)
			}
			if _, e = s.ReviewTreasuryMove(ctx, actor, bo.MoveDecision{Idx: idx, ExpectedState: bo.MoveApproved, Decision: bo.MoveCancel, Reason: "delayed cancel"}, nil, nil); e == nil {
				t.Fatal("cancelled signed proposal")
			}
			if _, e = exec.Advance(ctx, chain, idx, "other"); e == nil {
				t.Fatal("wrong signature")
			}
			if tc.name == "native" {
				report, e := s.AdminTreasury(ctx, actor, chainassets.SolanaDevnet, 1, wallets, &treasuryProbe{t: t, owner: settlementWallet})
				if e != nil || report.Assets[0].Headroom != "" || report.Assets[0].InternalInFlight.String() != "0.0001" || !report.Assets[0].Reserved.IsZero() {
					t.Fatal("in flight", report.Assets, e)
				}
			}
			if tc.name == "native" {
				// Generic send tools must not bypass the business binding.
				plain, e := chainsend.NewSolana(conn, sender, chain, chainreceipt.New(conn, transaction.New(db), chain))
				if e != nil {
					t.Fatal(e)
				}
				if _, e = plain.Step(ctx, chainsend.TreasuryMoveKey(r.Id)); !errors.Is(e, chainsend.ErrSolanaIntent) || node.submits.Load() != 0 {
					t.Fatal("unbound handler sent a treasury transaction", e)
				}
			}
			if _, e = exec.Advance(ctx, chain, idx, sig); !errors.Is(e, chainsend.ErrOutcomeUnknown) || node.submits.Load() != 1 {
				t.Fatal("lost response", e)
			}
			if tc.failed {
				node.failedSig.Store(sig)
			}
			if tc.name == "usdc" {
				node.restoredATA.Store(true)
			}
			if tc.name == "native" {
				node.principal.Store(100001)
				if _, e = exec.Advance(ctx, chain, idx, sig); e == nil {
					t.Fatal("wrong principal confirmed")
				}
				node.principal.Store(100000)
			}
			receipts := chainreceipt.New(conn, transaction.New(db), chain)
			recovery, e := chainsend.NewSolanaRecovery(db, chain, receipts, chainsend.SolanaRecoveryConfig{Sender: sender, RecoveryPolicy: chainsend.DefaultRecoveryPolicy()})
			if e != nil {
				t.Fatal(e)
			}
			if ran, e := recovery.WithTreasuryMove(s.SolMoves()).RunOne(ctx); !ran || e != nil {
				t.Fatal("recovery", ran, e)
			}
			expectedFunding := int64(0)
			if tc.name == "funded" {
				expectedFunding = funding
			}
			if ledgerCount(t, db, "ledger_voucher") != vouchers {
				t.Fatal("internal move posted to the USD ledger")
			}
			r, e = exec.Find(ctx, idx)
			if e != nil || r.ActiveSender.Valid || !r.FinishedAt.Valid || r.ActualFeeLamports != 5000 || r.FundedLamports != expectedFunding || r.FailureEvidence.Valid != tc.failed {
				t.Fatal("completion", r.State, r.ActualFeeLamports, r.FundedLamports, e)
			}
			if tc.failed {
				if r.State != bo.MoveFailed || ledgerCount(t, db, "chain_transfer_event") != 0 {
					t.Fatal("failed transfer was credited")
				}
			} else {
				if r.State != bo.MoveDelivered {
					t.Fatal("not delivered", r.State)
				}
				index := 0
				if tc.create {
					index = 1
				}
				if _, e = attrib.Match(ctx, chainreceipt.EventKey{Network: chainassets.SolanaDevnet, Kind: chainreceipt.SolanaInstruction, Signature: sig, Index: index}); !errors.Is(e, chainreceipt.ErrReceiveConflict) {
					t.Fatal("attribution", e)
				}
				checkInternalReceipt(t, ctx, s, actor, "100000")
			}
			if replay, e := exec.Advance(ctx, chain, idx, sig); e != nil || replay.State != r.State || node.submits.Load() != 1 || ledgerCount(t, db, "solana_payout") != 1 {
				t.Fatal("duplicate execution", e)
			}
		})
	}
}

func TestTreasuryExecutionMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "move_exec_migration")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(149); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO treasury_move(applicant_id,request_key,network,purpose,sender,recipient,asset_id,amount_atoms,fee_lamports,funding_lamports,reason,state,active_sender,reviewer_id,review_reason,reviewed_at)
        VALUES(1,REPEAT('a',64),'solana-devnet','sweep','source','target','solana-devnet:sol','10',5000,0,'test','approved','source',2,'verified',UTC_TIMESTAMP(6))`)
	for _, v := range []uint{150, 149, 150} {
		if err = m.Migrate(v); err != nil || ledgerCount(t, db, "treasury_move") != 1 {
			t.Fatal(v, err)
		}
	}
	mustExec(t, db, "UPDATE treasury_move SET state='sending',payout_id=1,payout_signature='signed'")
	if err = m.Migrate(149); err == nil || !strings.Contains(err.Error(), "ck_move_unsigned") {
		t.Fatal("unsafe downgrade", err)
	}
	var sig string
	if e := db.QueryRow("SELECT payout_signature FROM treasury_move WHERE id=1").Scan(&sig); e != nil || sig != "signed" {
		t.Fatal("lost binding", e)
	}
}
