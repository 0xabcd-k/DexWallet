//go:build integration

package integration

import (
	"context"
	"math/big"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/mr-tron/base58"
)

type moveProbe struct {
	fee, funding int64
	beforeReturn func()
}

func (p moveProbe) EstimateTONMove(context.Context, chainassets.TONWithdrawalConfig, string, string, int64) (chainassets.TONMovePlan, error) {
	panic("unexpected TON estimate")
}
func (p moveProbe) NileTreasuryFees(context.Context, string, string, string, string, int64) (chainassets.NileTreasuryCost, error) {
	panic("unexpected Nile estimate")
}
func (p moveProbe) BaseTreasuryBudget(context.Context, string, string, string, *big.Int, string) (string, error) {
	panic("unexpected Base estimate")
}

func (p moveProbe) Catalog() []chainassets.Network {
	n := (&treasuryProbe{}).Catalog()
	n[0].Assets = append(n[0].Assets, chainassets.Asset{ID: merchantTestUSDT, Decimals: 6})
	return n
}
func (p moveProbe) TreasuryMoveFees(_ context.Context, asset, sender, recipient, atoms string) (int64, int64, error) {
	if p.beforeReturn != nil {
		p.beforeReturn()
	}
	return p.fee, p.funding, nil
}

func TestTreasuryMoves(t *testing.T) {
	const name = "treasury_moves"
	ctx, db, _, s, _ := settlementFixture(t, name, false)
	ns := testRun.Name("redis", name)
	owner := reviewAdmin(t, db, s, ns)
	mustExec(t, db, "INSERT INTO admin_user(email,password_hash,must_change_password) VALUES('other@example.test','unused',0)")
	if e := testRun.Record("redis", ns+":backoffice:account:admin:2"); e != nil {
		t.Fatal(e)
	}
	reviewer := bo.Actor{Realm: bo.Admin, ID: 2, Version: 1}
	addr := func(n byte) string { return base58.Encode([]byte(strings.Repeat(string(n), 32))) }
	src, dst, other := addr(1), addr(2), addr(3)
	wallets := []bo.TreasuryAddress{{Address: dst, Role: bo.WalletWithdrawal}, {Address: other, Role: bo.WalletSettlement}, {Address: dst, Role: bo.WalletCollection}, {Address: addr(4), Role: bo.WalletSponsor}}
	mustExec(t, db, "INSERT INTO chain_receive_address(network,owner,route) VALUES('solana-devnet',?,'single_use')", src)
	q := bo.MoveRequest{RequestKey: strings.Repeat("a", 64), Purpose: bo.MoveSweep, Sender: src, Recipient: dst, AssetID: chainassets.SolanaDevnetUSDC, Quantity: "10.000001", Reason: "pool received funds"}
	node := moveProbe{fee: 5000, funding: 2039280}
	for _, change := range []func(*bo.MoveRequest){
		func(x *bo.MoveRequest) { x.Recipient = addr(5) },
		func(x *bo.MoveRequest) { x.Purpose = bo.MoveRebalance },
		func(x *bo.MoveRequest) { x.Sender = addr(4) },
		func(x *bo.MoveRequest) { x.Sender = dst; x.Recipient = other },
		func(x *bo.MoveRequest) { x.AssetID = chainassets.BaseSepoliaETH },
		func(x *bo.MoveRequest) { x.Quantity = "0.0000001" },
		func(x *bo.MoveRequest) { x.Quantity = "18446744073709.551616" },
		func(x *bo.MoveRequest) { x.Quantity = "1e2" },
	} {
		v := q
		change(&v)
		if _, e := s.ApplyTreasuryMove(ctx, owner, v, wallets, node); e == nil {
			t.Fatal("invalid request", v)
		}
	}
	if _, e := s.ApplyTreasuryMove(ctx, bo.Actor{ID: 1, Realm: bo.Merchant, Version: 1}, q, wallets, node); e == nil {
		t.Fatal("merchant applied")
	}
	// Two independent requests race for one source. Only one may be active.
	type result struct {
		r   bo.TreasuryMove
		err error
	}
	done := make(chan result, 2)
	for _, key := range []string{"a", "b"} {
		go func() {
			x := q
			x.RequestKey = strings.Repeat(key, 64)
			r, e := s.ApplyTreasuryMove(ctx, owner, x, wallets, node)
			done <- result{r, e}
		}()
	}
	a, b := <-done, <-done
	if a.err != nil {
		a, b = b, a
	}
	if a.err != nil || b.err == nil || a.r.AmountAtoms != "10000001" || a.r.FundingLamports != 2039280 || ledgerCount(t, db, "treasury_move") != 1 {
		t.Fatal(a, b)
	}
	q.RequestKey = a.r.RequestKey
	if r, e := s.ApplyTreasuryMove(ctx, owner, q, nil, nil); e != nil || r.Id != a.r.Id {
		t.Fatal("request replay", r, e)
	}
	q.Quantity = "1"
	if _, e := s.ApplyTreasuryMove(ctx, owner, q, nil, nil); e == nil {
		t.Fatal("request key reused for new amount")
	}
	idx, _ := s.Idx(bo.TreasuryMoveRealm, a.r.Id)
	d := bo.MoveDecision{Idx: idx, ExpectedState: bo.MovePending, Decision: bo.MoveApprove, Reason: "verified"}
	if _, e := s.ReviewTreasuryMove(ctx, owner, d, wallets, node); e == nil {
		t.Fatal("self approved")
	}
	if _, e := s.ReviewTreasuryMove(ctx, reviewer, d, nil, node); e == nil {
		t.Fatal("removed target approved")
	}
	for _, changed := range []moveProbe{{fee: 5001, funding: 2039280}, {fee: 5000}} {
		if _, e := s.ReviewTreasuryMove(ctx, reviewer, d, wallets, changed); e == nil {
			t.Fatal("changed fees", changed.fee)
		}
	}
	for i := 0; i < 2; i++ {
		r, e := s.ReviewTreasuryMove(ctx, reviewer, d, wallets, node)
		if e != nil || r.State != bo.MoveApproved || r.ReviewerId != 2 || !r.ActiveSender.Valid {
			t.Fatal("approval", r, e)
		}
	}
	d.Decision = bo.MoveCancel
	if _, e := s.ReviewTreasuryMove(ctx, owner, d, nil, nil); e == nil {
		t.Fatal("stale cancellation")
	}
	d.ExpectedState = bo.MoveApproved
	d.Reason = "no longer needed"
	r, e := s.ReviewTreasuryMove(ctx, owner, d, nil, nil)
	if e != nil || r.State != bo.MoveCancelled || r.ReviewReason != "verified" || r.CancelReason != d.Reason || r.ActiveSender.Valid {
		t.Fatal("cancelled", r, e)
	}
	q.Sender, q.Recipient, q.Purpose, q.AssetID, q.RequestKey = dst, other, bo.MoveRebalance, chainassets.SolanaDevnetSOL, strings.Repeat("c", 64)
	node.funding = 0
	r, e = s.ApplyTreasuryMove(ctx, owner, q, wallets, node)
	if e != nil || r.AmountAtoms != "1000000000" {
		t.Fatal("rebalance", r, e)
	}
	d.Idx, _ = s.Idx(bo.TreasuryMoveRealm, r.Id)
	d.ExpectedState, d.Decision = bo.MovePending, bo.MoveApprove
	node.beforeReturn = func() {
		mustExec(t, db, `INSERT INTO solana_payout(request_key,sender,recipient,lamports,blockhash,last_valid_height,message_hash,state)
          VALUES('existing',?,'recipient',1,'hash',5,REPEAT('a',64),'prepared')`, dst)
	}
	if _, e = s.ReviewTreasuryMove(ctx, reviewer, d, wallets, node); e == nil {
		t.Fatal("approved after payout appeared")
	}
	d.Decision = bo.MoveReject
	if _, e = s.ReviewTreasuryMove(ctx, reviewer, d, nil, nil); e != nil {
		t.Fatal(e)
	}
	q.Sender, q.Purpose, q.RequestKey, q.AssetID = src, bo.MoveSweep, strings.Repeat("d", 64), merchantTestUSDT
	node.beforeReturn = nil
	if r, e = s.ApplyTreasuryMove(ctx, owner, q, wallets, node); e != nil || r.AmountAtoms != "1000000" {
		t.Fatal("USDT", r, e)
	}
	rows, more, enabled, e := s.AdminTreasuryMoves(ctx, reviewer, chainassets.SolanaDevnet, bo.MoveActive, 1)
	if e != nil || more || !enabled || len(rows) != 1 || rows[0].Id != r.Id {
		t.Fatal("active", rows, e)
	}
	rows, _, _, e = s.AdminTreasuryMoves(ctx, owner, chainassets.SolanaDevnet, bo.ReconcileAll, 1)
	if e != nil || len(rows) != 3 || rows[1].State != bo.MoveRejected || rows[2].State != bo.MoveCancelled {
		t.Fatal("history", rows, e)
	}
	var audits int
	if e = db.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE target_realm='treasury_move' AND result=?", bo.ResultSuccess).Scan(&audits); e != nil || audits != 6 {
		t.Fatal("audit", audits, e)
	}
	if ledgerCount(t, db, "solana_payout") != 1 || ledgerCount(t, db, "chain_receive_request") != 0 || ledgerCount(t, db, "chain_transfer_event") != 0 {
		t.Fatal("approval executed or matched a transfer")
	}
}

func TestTreasuryMoveMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "move_migrate")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, v := range []uint{149, 148, 149} {
		if err = m.Migrate(v); err != nil {
			t.Fatal(v, err)
		}
	}
	mustExec(t, db, `INSERT INTO treasury_move(applicant_id,request_key,network,purpose,sender,recipient,asset_id,amount_atoms,fee_lamports,funding_lamports,reason,state,active_sender)
        VALUES(1,REPEAT('a',64),'solana-devnet','sweep','source','target','solana-devnet:sol','10',5000,0,'test','pending','source')`)
	if err = m.Migrate(148); err == nil || !strings.Contains(err.Error(), "ck_move_empty") || ledgerCount(t, db, "treasury_move") != 1 {
		t.Fatal("lost proposal", err)
	}
}
