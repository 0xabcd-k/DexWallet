//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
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
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type tonMoveProbe struct {
	*tonSurplusNode
	moveProbe
}

func (n *tonMoveProbe) Catalog() []chainassets.Network {
	return []chainassets.Network{{ID: chainassets.TONTestnet, Family: chainassets.TON, Enabled: true, Testnet: true, Assets: []chainassets.Asset{{ID: chainassets.TONTestnetNative, Decimals: 9}, {ID: chainassets.TONDepositTestUSDT, Contract: chainassets.TONDepositTestMaster, Decimals: 6}}}}
}

func (n *tonMoveProbe) TreasuryBalances(_ context.Context, network string, owners []string) ([]chainassets.Result, error) {
	var results []chainassets.Result
	for _, owner := range owners {
		results = append(results, chainassets.Result{Network: network, Address: owner, Items: []chainassets.Balance{
			{AssetID: chainassets.TONTestnetNative, Quantity: "1", Status: chainassets.StatusOK},
			{AssetID: chainassets.TONDepositTestUSDT, Quantity: "100", Status: chainassets.StatusOK},
		}})
	}
	return results, nil
}

func (n *tonMoveProbe) EstimateTONMove(ctx context.Context, c chainassets.TONWithdrawalConfig, asset, recipient string, atoms int64) (q chainassets.TONMovePlan, err error) {
	if asset == chainassets.TONDepositTestUSDT {
		q.Jetton, err = n.CheckTONUSDTSettlement(ctx, c, recipient, "", atoms)
	} else {
		q.Native, err = n.CheckTONSettlement(ctx, c, recipient, "", atoms)
	}
	return
}

func TestTONTreasuryExecution(t *testing.T) {
	for _, tc := range []struct {
		name, sample                string
		fee, storage, gain, funding int64
		failed                      bool
	}{
		{"native", "ton-v4-send", 387735, 8, 9963591, 0, false},
		{"skipped", "ton-withdrawal-skipped", 321602, 51, 0, 0, true},
		{"first", "first", 2771941, 34, 0, 974433, false},
		{"repeat", "repeat", 2771953, 27, 0, 0, false},
		{"bounce", "ton-jetton-withdrawal-bounce", 748404, 167, 0, 0, true},
		{"tokenfail", "ton-jetton-withdrawal-skipped", 374201, 14, 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f recoveryFixture
			if tc.sample == "first" || tc.sample == "repeat" {
				f = merchantJettonDelivery(t, tc.sample)
			} else {
				f = recoverySample(t, tc.sample)
			}
			name := "ton_move_" + tc.name
			ctx, db, _, s, _ := settlementTreasuryFixture(t, name, false, f.Intent.Sender, f.Intent.AssetID)
			node := &tonMoveProbe{tonSurplusNode: &tonSurplusNode{recoverySource: recoveryFixtureSource(t, f), seq: f.Intent.Seqno, funding: tc.funding}}
			token := f.Intent.AssetID == chainassets.TONDepositTestUSDT
			scale := int32(9)
			if token {
				scale = 6
			}
			qty := decimal.RequireFromString(f.Intent.Atoms).Shift(-scale).String()
			wallets := []bo.TreasuryAddress{{Address: f.Intent.Sender, Role: bo.WalletCollection}, {Address: f.Intent.Recipient, Role: bo.WalletWithdrawal}}
			req := bo.MoveRequest{RequestKey: strings.Repeat("a", 64), Purpose: bo.MoveSweep, Sender: f.Intent.Sender, Recipient: f.Intent.Recipient, AssetID: f.Intent.AssetID, Quantity: qty, Reason: "internal treasury sweep"}
			conn := sqlx.NewSqlConnFromDB(db)
			attrib := chainreceipt.NewAttribution(conn, node.Catalog())
			if !tc.failed {
				if err := attrib.Register(ctx, chainassets.TONTestnet, req.Recipient, chainreceipt.SingleUseAddress); err != nil {
					t.Fatal(err)
				}
				if _, err := attrib.Open(ctx, chainreceipt.ReceiveTerms{Key: "unrelated", Network: chainassets.TONTestnet, AssetID: req.AssetID, Payer: req.Sender, Atoms: f.Intent.Atoms, Purpose: chainreceipt.ReceiveDeposit, BeneficiaryID: 1, ExpiresAt: time.Now().Unix() + 600}); err != nil {
					t.Fatal(err)
				}
				mustExec(t, db, "UPDATE chain_receive_request SET opens_at=1 WHERE request_key='unrelated'")
			}
			actor, idx, r := approvedMove(t, ctx, name, db, s, node, req, wallets)
			vouchers := ledgerCount(t, db, "ledger_voucher")
			f.Intent.Key = chainsend.TreasuryMoveKey(r.Id)
			restoreRecoveryFixture(t, db, f)
			exec := s.TONMoves()
			tx := transaction.New(db)
			out := tonSender(t, db, tx, f.Wallet, nil, node)
			out.WithTreasuryMove(exec)
			receipts := chainreceipt.NewTON(conn, tx, node)
			if _, e := out.Step(ctx, f.Intent.Key, receipts); e == nil {
				t.Fatal("accepted unbound intent")
			}
			mustExec(t, db, "UPDATE treasury_move SET state='sending',ton_intent_id=(SELECT id FROM chain_send_intent WHERE request_key=?), payout_signature=? WHERE id=?", f.Intent.Key, f.Intent.BodyHash, r.Id)
			if tc.name == "first" {
				// A crash after indexing the receipt must leave the send recoverable.
				mustExec(t, db, "ALTER TABLE treasury_move ADD CONSTRAINT prevent_finish CHECK(state<>'delivered')")
				if _, err := out.Step(ctx, f.Intent.Key, receipts); err == nil || ledgerCount(t, db, "chain_transfer_event") != 1 {
					t.Fatal("finish rollback", err)
				}
				// A listener can see the payment before recovery_receipt_hash is set.
				k := chainreceipt.EventKey{Network: chainassets.TONTestnet, Kind: chainreceipt.TONJetton}
				if err := db.QueryRow("SELECT signature FROM chain_observed_transaction").Scan(&k.Signature); err != nil {
					t.Fatal(err)
				}
				if _, err := attrib.Match(ctx, k); !errors.Is(err, chainreceipt.ErrReceiveConflict) {
					t.Fatal("attributed pending internal receipt", err)
				}
				mustExec(t, db, "ALTER TABLE treasury_move DROP CHECK prevent_finish")
			}
			worker, err := chainsend.NewRecovery(db, out, receipts, recoveryConfig(f.Wallet))
			if err != nil {
				t.Fatal(err)
			}
			if worked, e := worker.RunOne(ctx); e != nil || !worked {
				t.Fatal("recover", worked, e)
			}
			done, e := exec.Find(ctx, idx)
			if e != nil || !done.ActualFeeNano.Valid || done.ActualFeeNano.Int64 != tc.fee || done.StorageNano != tc.storage || done.ActualGainNano != tc.gain || done.FundedNano != tc.funding || !done.FinishedAt.Valid || done.ActiveSender.Valid || done.FailureEvidence.Valid != tc.failed || done.JettonEvidence.Valid != (token && !tc.failed) {
				t.Fatal("final cost", done.State, done.ActualFeeNano, done.StorageNano, done.ActualGainNano, done.FundedNano, e)
			}
			if tc.failed {
				if done.State != bo.MoveFailed || ledgerCount(t, db, "chain_transfer_event") != 0 {
					t.Fatal("failed transfer credited")
				}
			} else {
				if done.State != bo.MoveDelivered {
					t.Fatal("not delivered")
				}
				k := chainreceipt.EventKey{Network: chainassets.TONTestnet, Signature: recoveryRow(t, worker, f.Intent.Key).ReceiptHash, Kind: chainreceipt.TONIncoming}
				if token {
					k.Kind = chainreceipt.TONJetton
				}
				if _, e = attrib.Match(ctx, k); !errors.Is(e, chainreceipt.ErrReceiveConflict) {
					t.Fatal("internal attribution", e)
				}
				book, e := s.AdminReceiptReconciliation(ctx, actor, bo.ReconcileAll, 1)
				if e != nil || book.IssueCount != 0 || book.Count != 1 || book.Totals[0].Internal.String() != f.Intent.Atoms || !book.Totals[0].External.Received.IsZero() {
					t.Fatal("customer receipt", book, e)
				}
				if token {
					node.lookup = func(context.Context) (chainassets.TONEvidence, error) {
						return chainassets.TONEvidence{}, errors.New("RPC offline")
					}
					if _, e := out.Step(ctx, f.Intent.Key, receipts); e != nil {
						t.Fatal("stored evidence", e)
					}
				}
			}
			if replay, e := exec.Advance(ctx, node, idx, f.Intent.BodyHash); e != nil || replay != done || node.submits != 0 || ledgerCount(t, db, "ledger_voucher") != vouchers {
				t.Fatal("duplicate transfer or USD posting", e)
			}
		})
	}
}

func TestTONTreasurySigning(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	src, err := wallet.AddressFromPubKey(pub, wallet.V4R2, wallet.DefaultSubwallet)
	if err != nil {
		t.Fatal(err)
	}
	from, to := src.StringRaw(), "0:"+strings.Repeat("b", 64)
	node := &tonMoveProbe{tonSurplusNode: &tonSurplusNode{recoverySource: &recoverySource{tonReceiptSource: &tonReceiptSource{proof: emptyRecoveryProof()}}, seq: 10}}
	const name = "ton_move_sign"
	ctx, db, _, s, _ := settlementTreasuryFixture(t, name, false, from, chainassets.TONDepositTestUSDT)
	wallets := []bo.TreasuryAddress{{Address: from, Role: bo.WalletSettlement}, {Address: to, Role: bo.WalletWithdrawal}}
	req := bo.MoveRequest{RequestKey: strings.Repeat("b", 64), Purpose: bo.MoveRebalance, Sender: from, Recipient: to, AssetID: chainassets.TONDepositTestUSDT, Quantity: "0.001", Reason: "replenish"}
	actor, idx, r := approvedMove(t, ctx, name, db, s, node, req, wallets)
	exec := s.TONMoves()
	if _, err = exec.Sign(ctx, node, wallets, idx, key, r.FeeCapNano-1); err == nil {
		t.Fatal("ignored operator limit")
	}
	node.tonSurplusNode.funding = 974433
	if _, err = exec.Sign(ctx, node, wallets, idx, key, r.FeeCapNano); err == nil {
		t.Fatal("new funding accepted")
	}
	node.tonSurplusNode.funding = 0
	_, wrong, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, e := exec.Sign(ctx, node, wallets, idx, wrong, r.FeeCapNano); e == nil || ledgerCount(t, db, "chain_send_intent") != 0 {
		t.Fatal("wrong source", e)
	}
	signed, err := exec.Sign(ctx, node, wallets, idx, key, r.FeeCapNano)
	if err != nil || signed.State != bo.MoveSending || !signed.ActiveSender.Valid {
		t.Fatal("sign", err)
	}
	if _, err = exec.Advance(ctx, node, idx, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong body hash")
	}
	if replay, e := exec.Sign(ctx, node, wallets, idx, key, r.FeeCapNano); e != nil || replay != signed {
		t.Fatal("duplicate signature", e)
	}
	report, err := s.AdminTreasury(ctx, actor, chainassets.TONTestnet, 1, wallets, node)
	if err != nil {
		t.Fatal(err)
	}
	internal := false
	for _, a := range report.Assets {
		if a.AssetID == req.AssetID {
			internal = a.InternalInFlight.String() == req.Quantity && a.Headroom == "" && a.Reserved.IsZero() && a.InFlight.IsZero()
		}
	}
	if !internal {
		t.Fatal("external liability or available funds", report.Assets)
	}
	node.seq++
	if _, err = exec.Advance(ctx, node, idx, signed.PayoutSignature); err == nil || node.submits != 0 {
		t.Fatal("stale wallet", err)
	}
	node.seq--
	for range 2 {
		if _, err = exec.Advance(ctx, node, idx, signed.PayoutSignature); !errors.Is(err, chainsend.ErrOutcomeUnknown) {
			t.Fatal("lost acknowledgement", err)
		}
	}
	pending, err := exec.Find(ctx, idx)
	if err != nil || pending != signed || node.submits != 1 || ledgerCount(t, db, "chain_send_intent") != 1 {
		t.Fatal("duplicate or released", node.submits, err)
	}
}

func TestTONTreasuryMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "move_ton_migration")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(152); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO treasury_move(applicant_id,request_key,network,purpose,sender,recipient,asset_id,amount_atoms,fee_lamports,funding_lamports,reason,state,active_sender,reviewer_id,review_reason,reviewed_at,base_payout_id,payout_signature,fee_wei)
       VALUES(1,REPEAT('a',64),'base-sepolia','sweep','a','b','base-sepolia:eth','10',0,0,'test','sending','a',2,'ok',UTC_TIMESTAMP(6),1,'original','5000')`)
	for _, v := range []uint{153, 152, 153} {
		if err = m.Migrate(v); err != nil {
			t.Fatal(v, err)
		}
		var sig string
		if err = db.QueryRow("SELECT payout_signature FROM treasury_move WHERE base_payout_id=1").Scan(&sig); err != nil || sig != "original" {
			t.Fatal("lost Base binding", err)
		}
	}
	mustExec(t, db, `INSERT INTO treasury_move(applicant_id,request_key,network,purpose,sender,recipient,asset_id,amount_atoms,fee_lamports,funding_lamports,reason,state,active_sender,fee_cap_nano,estimated_gain_nano)
       VALUES(1,REPEAT('b',64),'ton-testnet','sweep','a','b','ton-testnet:ton','100001',0,0,'test','pending','a','5000',85000)`)
	if err = m.Migrate(152); err == nil || !strings.Contains(err.Error(), "ck_move_before_ton") || ledgerCount(t, db, "treasury_move") != 2 {
		t.Fatal("unsafe downgrade", err)
	}
}
