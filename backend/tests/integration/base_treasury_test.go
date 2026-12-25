//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type baseMoveBalances struct{ *chainassets.Service }

func (b baseMoveBalances) TreasuryBalances(_ context.Context, network string, owners []string) ([]chainassets.Result, error) {
	var results []chainassets.Result
	for _, owner := range owners {
		results = append(results, chainassets.Result{Network: network, Address: owner, Items: []chainassets.Balance{
			{AssetID: chainassets.BaseSepoliaETH, Quantity: "1", Status: chainassets.StatusOK},
			{AssetID: baseusdc.AssetID, Quantity: "100", Status: chainassets.StatusOK},
		}})
	}
	return results, nil
}

// An estimate can fit at application but fail the next block's simulation.
type changedBaseMoveFee struct{ *chainassets.Service }

func (n changedBaseMoveFee) BaseTreasuryBudget(context.Context, string, string, string, *big.Int, string) (string, error) {
	return "", chainassets.ErrBaseWithdrawalTermsChanged
}

func TestBaseTreasuryReview(t *testing.T) {
	name := "base_move_review"
	ctx, db, _, s, _ := settlementTreasuryFixture(t, name, false, settlementBaseTreasury, chainassets.BaseSepoliaETH)
	ns := testRun.Name("redis", name)
	owner := reviewAdmin(t, db, s, ns)
	mustExec(t, db, "INSERT INTO admin_user(email,password_hash,must_change_password) VALUES('other@example.test','unused',0)")
	if e := testRun.Record("redis", ns+":backoffice:account:admin:2"); e != nil {
		t.Fatal(e)
	}
	reviewer := bo.Actor{Realm: bo.Admin, ID: 2, Version: 1}
	var nonce atomic.Uint64
	chain := baseReturnFeeRPC(t, settlementBaseTreasury, &nonce, nil)
	wallets := []bo.TreasuryAddress{{Address: settlementBaseTreasury, Role: bo.WalletCollection}, {Address: settlementBaseWallet, Role: bo.WalletWithdrawal}}
	q := bo.MoveRequest{RequestKey: strings.Repeat("c", 64), Purpose: bo.MoveSweep, Sender: settlementBaseTreasury, Recipient: settlementBaseWallet, AssetID: chainassets.BaseSepoliaETH, Quantity: "0.000000000000000001", Reason: "review exact wei"}
	for _, change := range []func(*bo.MoveRequest){
		func(p *bo.MoveRequest) { p.Quantity = "0.0000000000000000001" },
		func(p *bo.MoveRequest) { p.Quantity = "1.0000001"; p.AssetID = baseusdc.AssetID },
		func(p *bo.MoveRequest) { p.Recipient = "0x" + strings.ToUpper(p.Sender[2:]) },
	} {
		bad := q
		change(&bad)
		if _, e := s.ApplyTreasuryMove(ctx, owner, bad, wallets, chain); e == nil {
			t.Fatal("unsafe transfer", bad)
		}
	}
	r, err := s.ApplyTreasuryMove(ctx, owner, q, wallets, chain)
	if err != nil || r.AmountAtoms != "1" {
		t.Fatal("one wei", err)
	}
	idx, err := s.Idx(bo.TreasuryMoveRealm, r.Id)
	if err != nil {
		t.Fatal(err)
	}
	decision := bo.MoveDecision{Idx: idx, Decision: bo.MoveApprove, ExpectedState: bo.MovePending, Reason: "recheck"}
	_, err = s.ReviewTreasuryMove(ctx, reviewer, decision, wallets, changedBaseMoveFee{chain})
	var business *apperror.Error
	if !errors.As(err, &business) || business.Code != apperror.Conflict {
		t.Fatal("stale fee must be a conflict", err)
	}
	if pending, e := s.BaseMoves().Find(ctx, idx); e != nil || pending != r || ledgerCount(t, db, "base_payout") != 0 {
		t.Fatal("stale review changed terms", e)
	}
	q.AssetID, q.Quantity, q.RequestKey = baseusdc.AssetID, "0.1", strings.Repeat("d", 64)
	if _, e := s.ApplyTreasuryMove(ctx, owner, q, wallets, chain); e == nil {
		t.Fatal("overlapping ETH and USDC requests")
	}
}

func TestBaseTreasuryExecution(t *testing.T) {
	for _, tc := range []struct {
		name, asset, qty, atoms string
		failed                  bool
	}{
		{"eth", chainassets.BaseSepoliaETH, "0.001000000000000001", "1000000000000001", false},
		{"usdc", baseusdc.AssetID, "1.000001", "1000001", false},
		{"eth_fail", chainassets.BaseSepoliaETH, "0.01", "10000000000000000", true},
		{"usdc_fail", baseusdc.AssetID, "0.001", "1000", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key, err := crypto.GenerateKey()
			if err != nil {
				t.Fatal(err)
			}
			sender := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
			name := "move_base_" + tc.name
			ctx, db, _, s, _ := settlementTreasuryFixture(t, name, false, sender, tc.asset)
			conn := sqlx.NewSqlConnFromDB(db)
			var nonce atomic.Uint64
			chain := baseReturnFeeRPC(t, sender, &nonce, nil)
			wallets := []bo.TreasuryAddress{{Address: sender, Role: bo.WalletCollection}, {Address: settlementBaseWallet, Role: bo.WalletWithdrawal}}
			req := bo.MoveRequest{RequestKey: strings.Repeat("a", 64), Purpose: bo.MoveSweep, Sender: crypto.PubkeyToAddress(key.PublicKey).Hex(), Recipient: settlementBaseWallet, AssetID: tc.asset, Quantity: tc.qty, Reason: "internal collection"}
			if tc.asset == baseusdc.AssetID {
				req.Purpose = bo.MoveRebalance
				wallets[0].Role = bo.WalletSettlement
			}
			attrib := chainreceipt.NewAttribution(conn, chain.Catalog())
			if err = attrib.Register(ctx, chainassets.BaseSepolia, req.Recipient, chainreceipt.SingleUseAddress); err != nil {
				t.Fatal(err)
			}
			if _, err = attrib.Open(ctx, chainreceipt.ReceiveTerms{Key: "unrelated", Network: chainassets.BaseSepolia, AssetID: tc.asset, Payer: sender, Atoms: tc.atoms, Purpose: chainreceipt.ReceiveDeposit, BeneficiaryID: 1, ExpiresAt: time.Now().Unix() + 600}); err != nil {
				t.Fatal(err)
			}
			mustExec(t, db, "UPDATE chain_receive_request SET opens_at=UNIX_TIMESTAMP()-10 WHERE request_key='unrelated'")
			vouchers := ledgerCount(t, db, "ledger_voucher")
			actor, idx, approved := approvedMove(t, ctx, name, db, s, chain, req, wallets)
			cap, ok := new(big.Int).SetString(approved.FeeWei, 10)
			if !ok || cap.Sign() <= 0 || approved.FeeLamports != 0 || approved.AmountAtoms != tc.atoms || approved.Sender != sender {
				t.Fatal("invalid approved terms", approved)
			}
			exec := s.BaseMoves()
			if _, err = s.SolMoves().Find(ctx, idx); err == nil {
				t.Fatal("wrong-chain signing route")
			}
			if _, err = exec.Sign(ctx, chain, wallets, idx, key, new(big.Int).Sub(cap, big.NewInt(1))); err == nil {
				t.Fatal("ignored operator limit")
			}
			wrongNetwork := append([]bo.TreasuryAddress(nil), wallets...)
			wrongNetwork[1].Network = chainassets.SolanaDevnet
			if _, err = exec.Sign(ctx, chain, wrongNetwork, idx, key, cap); err == nil {
				t.Fatal("accepted a different network")
			}
			if tc.name == "eth" {
				mustExec(t, db, "ALTER TABLE treasury_move ADD CONSTRAINT ck_test_bind CHECK(state<>'sending')")
				if _, err = exec.Sign(ctx, chain, wallets, idx, key, cap); err == nil || ledgerCount(t, db, "base_payout") != 0 || ledgerCount(t, db, "merchant_base_nonce") != 0 {
					t.Fatal("incomplete binding reserved nonce", err)
				}
				mustExec(t, db, "ALTER TABLE treasury_move DROP CHECK ck_test_bind")
			}
			r, err := exec.Sign(ctx, chain, wallets, idx, key, cap)
			if err != nil || r.State != bo.MoveSending || r.PayoutSignature == "" || r.ActualFeeWei != "" || !r.ActiveSender.Valid {
				t.Fatal("sign", r.State, err)
			}
			if again, e := exec.Sign(ctx, chain, wallets, idx, key, cap); e != nil || again != r {
				t.Fatal("sign replay", e)
			}
			if _, err = exec.Advance(ctx, chain, idx, "unrelated"); err == nil {
				t.Fatal("accepted wrong hash")
			}
			if _, err = s.ReviewTreasuryMove(ctx, actor, bo.MoveDecision{Idx: idx, ExpectedState: bo.MoveApproved, Decision: bo.MoveCancel, Reason: "stale cancellation"}, nil, nil); err == nil {
				t.Fatal("cancelled signed move")
			}
			report, err := s.AdminTreasury(ctx, actor, chainassets.BaseSepolia, 1, wallets, baseMoveBalances{chain})
			if err != nil {
				t.Fatal(err)
			}
			seen := false
			for _, a := range report.Assets {
				if a.AssetID == tc.asset {
					seen = a.InternalInFlight.String() == tc.qty && a.Headroom == "" && a.Reserved.IsZero() && a.InFlight.IsZero()
				}
			}
			if !seen {
				t.Fatal("external liability or available funds", report.Assets)
			}
			var wire, request string
			if err = db.QueryRow("SELECT signed_tx,request_key FROM base_payout WHERE tx_hash=?", r.PayoutSignature).Scan(&wire, &request); err != nil {
				t.Fatal(err)
			}
			var tx types.Transaction
			if err = tx.UnmarshalBinary(hexutil.MustDecode(wire)); err != nil {
				t.Fatal(err)
			}
			obs := uncertainSurplus{&uncertainBaseSettlement{historicalBaseDeposit: &historicalBaseDeposit{hash: r.PayoutSignature, e: chainassets.BaseEvidence{Transaction: json.RawMessage("null"), Receipt: json.RawMessage("null")}}, pending: tx.Nonce()}}
			send, err := chainsend.NewBase(conn, sender, obs, chainreceipt.NewBase(conn, transaction.New(db), obs))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = send.Prepare(ctx, request, chainsend.BaseTransfer{AssetID: tc.asset, Recipient: r.Recipient, WeiAmount: r.AmountAtoms}); !errors.Is(err, chainsend.ErrInvalidRequest) {
				t.Fatal("unreviewed use of reserved key", err)
			}
			if _, err = send.Step(ctx, request); err == nil || obs.attempts != 0 {
				t.Fatal("unbound transfer")
			}
			send.WithTreasuryMove(exec)
			if _, err = send.Step(ctx, request); !errors.Is(err, chainsend.ErrOutcomeUnknown) || obs.attempts != 1 || obs.checked == nil || obs.checked.Cmp(cap) != 0 {
				t.Fatal("lost response", err, obs.checked)
			}
			obs.pending = tx.Nonce()
			if _, err = send.Step(ctx, request); !errors.Is(err, chainsend.ErrOutcomeUnknown) || obs.attempts != 1 {
				t.Fatal("resubmitted unknown transfer", err)
			}
			obs.e = returnEvidence(t, &tx, time.Now().Unix(), !tc.failed)
			final := obs.e.Finalized
			obs.e.Finalized = json.RawMessage(`{"number":"0x63","hash":"0x0000000000000000000000000000000000000000000000000000000000000001"}`)
			if _, err = send.Step(ctx, request); !errors.Is(err, chainreceipt.ErrUnconfirmed) {
				t.Fatal("premature finality", err)
			}
			if pending, e := exec.Find(ctx, idx); e != nil || pending != r {
				t.Fatal("lost pending source or prematurely charged", e)
			}
			obs.e.Finalized = final
			worker := baseScheduler(t, db, sender, obs, obs, 5).WithTreasuryMove(exec)
			if ran, e := worker.RunOne(ctx); !ran || e != nil {
				t.Fatal("restart", ran, e)
			}
			done, err := exec.Find(ctx, idx)
			if err != nil || !done.FinishedAt.Valid || done.ActiveSender.Valid || done.FailureEvidence.Valid != tc.failed || done.ActualFeeWei != "4200000000000" || done.PayoutSignature != r.PayoutSignature {
				t.Fatal("final fee or binding", done.State, done.ActualFeeWei, err)
			}
			if tc.failed {
				if done.State != bo.MoveFailed || ledgerCount(t, db, "chain_transfer_event") != 0 {
					t.Fatal("credited failed transfer")
				}
			} else {
				if done.State != bo.MoveDelivered {
					t.Fatal("undelivered")
				}
				k := chainreceipt.EventKey{Network: r.Network, Kind: chainreceipt.EVMValue, Signature: r.PayoutSignature}
				if tc.asset == baseusdc.AssetID {
					k.Kind, k.Index = chainreceipt.EVMLog, 5
				}
				if _, err = attrib.Match(ctx, k); !errors.Is(err, chainreceipt.ErrReceiveConflict) {
					t.Fatal("attribution", err)
				}
				book, e := s.AdminReceiptReconciliation(ctx, actor, bo.ReconcileAll, 1)
				if e != nil || book.IssueCount != 0 || book.Count != 1 || book.Totals[0].Internal.String() != tc.atoms || !book.Totals[0].External.Received.IsZero() {
					t.Fatal("customer receipt", book, e)
				}
			}
			replay, e := exec.Advance(ctx, chain, idx, r.PayoutSignature)
			if e != nil || replay != done || obs.attempts != 1 || ledgerCount(t, db, "base_payout") != 1 || ledgerCount(t, db, "ledger_voucher") != vouchers {
				t.Fatal("duplicate send or USD posting", e)
			}
		})
	}
}

func TestBaseTreasuryMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "move_base_migration")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(150); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO treasury_move(applicant_id,request_key,network,purpose,sender,recipient,asset_id,amount_atoms,fee_lamports,funding_lamports,reason,state,active_sender,reviewer_id,review_reason,reviewed_at,payout_id,payout_signature)
       VALUES(1,REPEAT('a',64),'solana-devnet','sweep','a','b','solana-devnet:sol','10',5000,0,'test','sending','a',2,'ok',UTC_TIMESTAMP(6),1,'original')`)
	for _, v := range []uint{151, 150, 151} {
		if err = m.Migrate(v); err != nil {
			t.Fatal(v, err)
		}
		var sig string
		if err = db.QueryRow("SELECT payout_signature FROM treasury_move WHERE payout_id=1").Scan(&sig); err != nil || sig != "original" {
			t.Fatal("lost Devnet binding", err)
		}
	}
	mustExec(t, db, `INSERT INTO treasury_move(applicant_id,request_key,network,purpose,sender,recipient,asset_id,amount_atoms,fee_lamports,funding_lamports,reason,state,active_sender,fee_wei)
       VALUES(1,REPEAT('b',64),'base-sepolia','sweep','a','b','base-sepolia:eth','100000000000000000001',0,0,'test','pending','a','5000')`)
	if err = m.Migrate(150); err == nil || !strings.Contains(err.Error(), "ck_move_sol_only") || ledgerCount(t, db, "treasury_move") != 2 {
		t.Fatal("unsafe downgrade", err)
	}
}
