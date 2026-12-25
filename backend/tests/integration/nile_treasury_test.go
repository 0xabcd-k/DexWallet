//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type nileMoveBalances struct{ *chainassets.Service }

func (b nileMoveBalances) TreasuryBalances(_ context.Context, network string, owners []string) ([]chainassets.Result, error) {
	var results []chainassets.Result
	for _, owner := range owners {
		results = append(results, chainassets.Result{Network: network, Address: owner, Items: []chainassets.Balance{
			{AssetID: chainassets.TRONNileTRX, Quantity: "1", Status: chainassets.StatusOK},
			{AssetID: chainassets.NileWithdrawalUSDT, Quantity: "100", Status: chainassets.StatusOK},
		}})
	}
	return results, nil
}

func TestNileTreasuryReview(t *testing.T) {
	name := "nile_move_review"
	_, sender, address := nileSettlementTreasury(t)
	ctx, db, _, s, _ := settlementTreasuryFixture(t, name, false, sender, chainassets.NileWithdrawalUSDT)
	ns := testRun.Name("redis", name)
	owner := reviewAdmin(t, db, s, ns)
	mustExec(t, db, "INSERT INTO admin_user(email,password_hash,must_change_password) VALUES('other@example.test','unused',0)")
	if e := testRun.Record("redis", ns+":backoffice:account:admin:2"); e != nil {
		t.Fatal(e)
	}
	reviewer := bo.Actor{Realm: bo.Admin, ID: 2, Version: 1}
	var active atomic.Bool
	active.Store(true)
	chain := nileSettlementPrices(t, nileSettlementRPC(t, address, &active), "0.3", "1")
	wallets := []bo.TreasuryAddress{{Address: sender, Role: bo.WalletCollection}, {Address: nileWithdrawalRecipient, Role: bo.WalletWithdrawal}}
	q := bo.MoveRequest{RequestKey: strings.Repeat("c", 64), Purpose: bo.MoveSweep, Sender: sender, Recipient: nileWithdrawalRecipient, AssetID: chainassets.TRONNileTRX, Quantity: "0.000001", Reason: "review Nile activation costs"}
	// The source has 93.8685 TRX and enough bandwidth now. It cannot fund
	// 93.8 TRX and the complete burn if resources are spent before inclusion.
	for _, v := range []string{"93.8", "0.0000001", "9223372036854.775808"} {
		bad := q
		bad.Quantity = v
		if _, e := s.ApplyTreasuryMove(ctx, owner, bad, wallets, chain); e == nil {
			t.Fatal("invalid amount or insufficient fee reserve", v)
		}
	}
	r, err := s.ApplyTreasuryMove(ctx, owner, q, wallets, chain)
	if err != nil || r.AmountAtoms != "1" {
		t.Fatal("one sun", err)
	}
	idx, err := s.Idx(bo.TreasuryMoveRealm, r.Id)
	if err != nil {
		t.Fatal(err)
	}
	decision := bo.MoveDecision{Idx: idx, Decision: bo.MoveApprove, ExpectedState: bo.MovePending, Reason: "recheck"}
	active.Store(false)
	_, err = s.ReviewTreasuryMove(ctx, reviewer, decision, wallets, chain)
	var business *apperror.Error
	if !errors.As(err, &business) || business.Code != apperror.Conflict {
		t.Fatal("stale fee must be a conflict", err)
	}
	if pending, e := s.NileMoves().Find(ctx, idx); e != nil || pending != r || ledgerCount(t, db, "tron_payout") != 0 {
		t.Fatal("stale review changed terms", e)
	}
	active.Store(true)
	q.AssetID, q.Quantity, q.RequestKey = chainassets.NileWithdrawalUSDT, "0.1", strings.Repeat("d", 64)
	if _, e := s.ApplyTreasuryMove(ctx, owner, q, wallets, chain); e == nil {
		t.Fatal("overlapping TRX and USDT requests")
	}
}

func TestNileTreasuryExecution(t *testing.T) {
	for _, tc := range []struct {
		name, asset    string
		fee, bandwidth int64
		failed, first  bool
	}{
		{"free", chainassets.TRONNileTRX, 0, 0, false, false},
		{"activation", chainassets.TRONNileTRX, 1100000, 100000, false, true},
		{"failed", chainassets.TRONNileTRX, 100000, 100000, true, false},
		{"energy", chainassets.NileWithdrawalUSDT, 1465000, 0, false, false},
		{"first", chainassets.NileWithdrawalUSDT, 2965000, 0, false, true},
		{"revert", chainassets.NileWithdrawalUSDT, 1000000, 0, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key, sender, owner := nileSettlementTreasury(t)
			var active atomic.Bool
			active.Store(!tc.first)
			name := "move_nile_" + tc.name
			ctx, db, _, s, _ := settlementTreasuryFixture(t, name, false, sender, tc.asset)
			chain := nileSettlementPrices(t, nileSettlementRPC(t, owner, &active), "0.3", "1")
			conn := sqlx.NewSqlConnFromDB(db)
			wallets := []bo.TreasuryAddress{{Address: sender, Role: bo.WalletCollection}, {Address: nileWithdrawalRecipient, Role: bo.WalletWithdrawal}}
			req := bo.MoveRequest{RequestKey: strings.Repeat("a", 64), Purpose: bo.MoveSweep, Sender: sender, Recipient: nileWithdrawalRecipient, AssetID: tc.asset, Quantity: "0.733", Reason: "test internal move"}
			token := tc.asset == chainassets.NileWithdrawalUSDT
			if token {
				req.Purpose = bo.MoveRebalance
				wallets[0].Role = bo.WalletSettlement
			}
			attrib := chainreceipt.NewAttribution(conn, chain.Catalog())
			if err := attrib.Register(ctx, chainassets.TRONNile, req.Recipient, chainreceipt.SingleUseAddress); err != nil {
				t.Fatal(err)
			}
			if _, err := attrib.Open(ctx, chainreceipt.ReceiveTerms{Key: "unrelated", Network: chainassets.TRONNile, AssetID: tc.asset, Payer: sender, Atoms: "733000", Purpose: chainreceipt.ReceiveDeposit, BeneficiaryID: 1, ExpiresAt: time.Now().Unix() + 600}); err != nil {
				t.Fatal(err)
			}
			mustExec(t, db, "UPDATE chain_receive_request SET opens_at=1 WHERE request_key='unrelated'")
			vouchers := ledgerCount(t, db, "ledger_voucher")
			actor, idx, approved := approvedMove(t, ctx, name, db, s, chain, req, wallets)
			if approved.AmountAtoms != "733000" || approved.FeeCapSun <= 0 || approved.ActualFeeSun.Valid || tc.first != (approved.FirstReceiptFeeSun > 0) || token != (approved.EnergyLimitSun > 0) {
				t.Fatal("invalid approved costs", approved)
			}
			exec := s.NileMoves()
			if _, err := exec.Sign(ctx, chain, wallets, idx, key, approved.FeeCapSun-1); err == nil {
				t.Fatal("operator limit ignored")
			}
			if !tc.first {
				active.Store(false)
				if _, err := exec.Sign(ctx, chain, wallets, idx, key, approved.FeeCapSun); !errors.Is(err, chainassets.ErrNileWithdrawalTermsChanged) {
					t.Fatal("new cost accepted at signing", err)
				}
				active.Store(true)
			}
			badKey, _, _ := nileSettlementTreasury(t)
			if _, err := exec.Sign(ctx, chain, wallets, idx, badKey, approved.FeeCapSun); err == nil || ledgerCount(t, db, "tron_payout") != 0 {
				t.Fatal("wrong key accepted", err)
			}
			r, err := exec.Sign(ctx, chain, wallets, idx, key, approved.FeeCapSun)
			if err != nil || r.State != bo.MoveSending || !r.TronPayoutId.Valid || r.ActualFeeSun.Valid {
				t.Fatal("signed transfer", err)
			}
			if replay, e := exec.Sign(ctx, chain, wallets, idx, key, approved.FeeCapSun); e != nil || replay != r {
				t.Fatal("duplicate signature", e)
			}
			if _, err = exec.Advance(ctx, chain, idx, "wrong"); !errors.Is(err, chainsend.ErrConflict) {
				t.Fatal("wrong txID accepted", err)
			}
			report, err := s.AdminTreasury(ctx, actor, chainassets.TRONNile, 1, wallets, nileMoveBalances{chain})
			if err != nil {
				t.Fatal(err)
			}
			seen := false
			for _, a := range report.Assets {
				if a.AssetID == tc.asset {
					seen = a.InternalInFlight.String() == req.Quantity && a.Headroom == "" && a.Reserved.IsZero() && a.InFlight.IsZero()
				}
			}
			if !seen {
				t.Fatal("external liability or available funds", report.Assets)
			}
			p, err := pm.NewTronPayoutModel(conn).FindOne(ctx, r.TronPayoutId.Int64)
			if err != nil {
				t.Fatal(err)
			}
			src := &tronReceiptSource{proof: chainassets.TRONEvidence{Genesis: loadTRONPayout(t, "withdrawal-trx").Evidence.Genesis, Transaction: json.RawMessage("{}"), Info: json.RawMessage("{}")}}
			node := &merchantNileTokenNode{&tronUSDTNode{tronSendNode: &tronSendNode{head: tronnative.Head{ID: p.RefBlockId, Height: p.RefHeight, Timestamp: p.TimestampMs}}, contract: p.TokenContract}, chain}
			broadcasts := 0
			node.submit = func(tronnative.Signed) error { broadcasts++; return errors.New("lost reply") }
			node.submitToken = node.submit
			receipts := chainreceipt.NewTRON(conn, transaction.New(db), src)
			send, err := chainsend.NewTRON(conn, sender, node, receipts)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = send.Step(ctx, p.RequestKey); !errors.Is(err, chainsend.ErrConflict) {
				t.Fatal("missing treasury handler", err)
			}
			send.WithTreasuryMove(exec)
			if !tc.first {
				active.Store(false)
				if _, err = send.Step(ctx, p.RequestKey); !errors.Is(err, chainassets.ErrNileWithdrawalTermsChanged) || broadcasts != 0 {
					t.Fatal("unapproved premium at broadcast", err)
				}
				active.Store(true)
			}
			for i := 0; i < 2; i++ {
				if _, err = send.Step(ctx, p.RequestKey); !errors.Is(err, chainsend.ErrOutcomeUnknown) || broadcasts != 1 {
					t.Fatal("ambiguous submission", broadcasts, err)
				}
			}
			src.proof = nileSettlementEvidence(t, p, owner, tc.fee, tc.bandwidth, tc.failed)
			worker, err := chainsend.NewTRONRecovery(db, node, receipts, chainsend.TRONRecoveryConfig{Sender: sender, RecoveryPolicy: chainsend.DefaultRecoveryPolicy()})
			if err != nil {
				t.Fatal(err)
			}
			if worked, e := worker.WithTreasuryMove(exec).RunOne(ctx); !worked || e != nil {
				t.Fatal("recovery", worked, e)
			}
			done, err := exec.Find(ctx, idx)
			if err != nil || !done.FinishedAt.Valid || done.ActiveSender.Valid || done.FailureEvidence.Valid != tc.failed || !done.ActualFeeSun.Valid || done.ActualFeeSun.Int64 != tc.fee || done.PayoutSignature != r.PayoutSignature {
				t.Fatal("final fee or binding", done.State, done.ActualFeeSun, err)
			}
			if tc.failed {
				if done.State != bo.MoveFailed || ledgerCount(t, db, "chain_transfer_event") != 0 {
					t.Fatal("credited failed transfer")
				}
			} else {
				if done.State != bo.MoveDelivered {
					t.Fatal("undelivered")
				}
				k := chainreceipt.EventKey{Network: r.Network, Kind: chainreceipt.TRONTransfer, Signature: r.PayoutSignature}
				if token {
					k.Kind = chainreceipt.TRONLog
				}
				if _, err = attrib.Match(ctx, k); !errors.Is(err, chainreceipt.ErrReceiveConflict) {
					t.Fatal("attribution", err)
				}
				book, e := s.AdminReceiptReconciliation(ctx, actor, bo.ReconcileAll, 1)
				if e != nil || book.IssueCount != 0 || book.Count != 1 || book.Totals[0].Internal.String() != approved.AmountAtoms || !book.Totals[0].External.Received.IsZero() {
					t.Fatal("customer receipt", book, e)
				}
			}
			replay, e := exec.Advance(ctx, chain, idx, r.PayoutSignature)
			if e != nil || replay != done || broadcasts != 1 || ledgerCount(t, db, "tron_payout") != 1 || ledgerCount(t, db, "ledger_voucher") != vouchers {
				t.Fatal("duplicate send or USD posting", e)
			}
		})
	}
}

func TestNileTreasuryMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "move_nile_migration")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(151); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO treasury_move(applicant_id,request_key,network,purpose,sender,recipient,asset_id,amount_atoms,fee_lamports,funding_lamports,reason,state,active_sender,reviewer_id,review_reason,reviewed_at,base_payout_id,payout_signature,fee_wei)
       VALUES(1,REPEAT('a',64),'base-sepolia','sweep','a','b','base-sepolia:eth','10',0,0,'test','sending','a',2,'ok',UTC_TIMESTAMP(6),1,'original','5000')`)
	for _, v := range []uint{152, 151, 152} {
		if err = m.Migrate(v); err != nil {
			t.Fatal(v, err)
		}
		var sig string
		if err = db.QueryRow("SELECT payout_signature FROM treasury_move WHERE base_payout_id=1").Scan(&sig); err != nil || sig != "original" {
			t.Fatal("lost Base binding", err)
		}
	}
	mustExec(t, db, `INSERT INTO treasury_move(applicant_id,request_key,network,purpose,sender,recipient,asset_id,amount_atoms,fee_lamports,funding_lamports,reason,state,active_sender,fee_cap_sun)
       VALUES(1,REPEAT('b',64),'tron-nile','sweep','a','b','tron-nile:trx','100001',0,0,'test','pending','a','5000')`)
	if err = m.Migrate(151); err == nil || !strings.Contains(err.Error(), "ck_move_before_nile") || ledgerCount(t, db, "treasury_move") != 2 {
		t.Fatal("unsafe downgrade", err)
	}
}
