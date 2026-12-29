//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/shopspring/decimal"
)

// Recheck the same evidence accepted by the automatic listeners. Registration
// in this isolated database replays the original collection window.
func TestReceiptLiabilityAttribution(t *testing.T) {
	const name = "receipt_balance"
	ctx, db, _, s, _ := settlementFixture(t, name, false)
	actor := reviewAdmin(t, db, s, testRun.Name("redis", name))
	read := func() ([]bo.AdminException, []chainreceipt.ReceiptLiability) {
		t.Helper()
		rows, more, snapshot, err := s.AdminExceptions(ctx, actor, bo.ExceptionReceipts, 1, false)
		if err != nil || more {
			t.Fatal("receipt ledger", err, more)
		}
		return rows, snapshot.Liabilities
	}
	for i, sample := range []string{"sol", "base-usdc", "tron-trx", "ton-collection-jetton"} {
		t.Run(sample, func(t *testing.T) {
			receipt := recordCollectionFixture(t, db, sample)
			a, terms, key := collectionSetup(db, receipt)
			terms.Key = fmt.Sprintf("case-%d", i)
			route := chainreceipt.SingleUseAddress
			var other string
			if sample == "ton-collection-jetton" {
				route = chainreceipt.TONMemo
			}
			if err := a.Register(ctx, terms.Network, terms.Recipient, route); err != nil {
				t.Fatal(err)
			}
			if _, err := a.Open(ctx, terms); err != nil {
				t.Fatal(err)
			}
			if route == chainreceipt.TONMemo {
				var fixture struct{ Collection chainreceipt.ReceiveRequest }
				raw, err := os.ReadFile("../../logic/chainreceipt/testdata/" + sample + ".json")
				if err != nil {
					t.Fatal(err)
				}
				if err = json.Unmarshal(raw, &fixture); err != nil {
					t.Fatal(err)
				}
				mustExec(t, db, "UPDATE chain_receive_request SET payment_reference=? WHERE request_key=?", fixture.Collection.Reference, terms.Key)
				q := terms
				q.Key = "another-request"
				q.BeneficiaryID++
				if _, err = a.Open(ctx, q); err != nil {
					t.Fatal(err)
				}
				var id int64
				if err = db.QueryRow("SELECT id FROM chain_receive_request WHERE request_key=?", q.Key).Scan(&id); err != nil {
					t.Fatal(err)
				}
				if other, err = s.Idx(bo.ReceiveRequestRealm, id); err != nil {
					t.Fatal(err)
				}
			}
			mustExec(t, db, "UPDATE chain_receive_request SET opens_at=1,expires_at=4102444800")
			rows, balances := read()
			amount := decimal.RequireFromString(terms.Atoms).Shift(-int32(receipt.Event.Decimals)).String()
			if len(rows) != 1 || !rows[0].CanMatch || rows[0].RequestIdx == "" || rows[0].LiabilityQuantity != amount || len(balances) != 1 || balances[0].Quantity != amount || balances[0].AssetID != terms.AssetID {
				t.Fatal("verified event and balance", rows, balances)
			}
			cmd := bo.ReceiptMatch{EventIdx: rows[0].Idx, RequestIdx: rows[0].RequestIdx, Signature: key.Signature, Reason: "original receipt review"}
			if other != "" {
				wrong := cmd
				wrong.RequestIdx = other
				if err := s.MatchReceipt(ctx, actor, wrong); err == nil {
					t.Fatal("accepted a different memo on the same address")
				}
				if r, b := read(); len(r) != 1 || len(b) != 1 {
					t.Fatal("wrong memo consumed liability", r, b)
				}
			}
			if sample == "base-usdc" {
				// The listener and an operator may both see the event as unassigned.
				done := make(chan error, 1)
				go func() { _, e := a.Match(ctx, key); done <- e }()
				manual := s.MatchReceipt(ctx, actor, cmd)
				automatic := <-done
				if manual != nil || automatic != nil {
					t.Fatal("concurrent match", manual, automatic)
				}
			}
			for range 2 {
				if err := s.MatchReceipt(ctx, actor, cmd); err != nil {
					t.Fatal("exact match", err)
				}
			}
			found, err := a.Find(ctx, terms.Key)
			if err != nil || found.Event == nil || *found.Event != key || found.BeneficiaryID != terms.BeneficiaryID {
				t.Fatal(found, err)
			}
			if r, b := read(); len(r) != 0 || len(b) != 0 {
				t.Fatal("already matched", r, b)
			}
		})
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM ledger_voucher").Scan(&count); err != nil || count != 0 {
		t.Fatal("attribution wrote USD ledger", count, err)
	}
}

func reconciledReceipt(t *testing.T, ctx context.Context, s *bo.Service, admin bo.Actor, eventIdx string) bo.ReceiptLine {
	t.Helper()
	report, err := s.AdminReceiptReconciliation(ctx, admin, bo.ReconcileAll, 1)
	if err != nil || report.IssueCount != 0 {
		t.Fatal("receipt differences", err, report)
	}
	for _, r := range report.Items {
		if r.EventIdx == eventIdx {
			return r
		}
	}
	t.Fatal("missing receipt", eventIdx)
	return bo.ReceiptLine{}
}

func TestReceiptLiabilityAmounts(t *testing.T) {
	const name = "receipt_atoms"
	ctx, db, _, s, _ := settlementFixture(t, name, false)
	actor := reviewAdmin(t, db, s, testRun.Name("redis", name))
	mustExec(t, db, "INSERT INTO chain_receive_address(network,owner,route) VALUES('base-sepolia','recipient','single_use'),('base-sepolia','treasury','single_use')")
	mustExec(t, db, `INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
       VALUES('base-sepolia','test-hash',1,'sender','0',REPEAT('b',64),'{"Block":{"Timestamp":"0x1"}}')`)
	const insert = `INSERT INTO chain_transfer_event(transaction_id,event_kind,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
       VALUES(1,'evm_log',?,'base-sepolia:test-asset','','',18,'from',?,'recipient','recipient',?)`
	// Carry across the 39-digit split and exceed MySQL's maximum DECIMAL.
	mustExec(t, db, insert, 0, "outside", "1"+strings.Repeat("0", 38)+strings.Repeat("9", 39))
	mustExec(t, db, insert, 1, "outside", "1")
	mustExec(t, db, insert, 2, "treasury", "1")
	rows, _, snapshot, err := s.AdminExceptions(ctx, actor, bo.ExceptionReceipts, 1, false)
	if err != nil || len(rows) != 3 || len(snapshot.Liabilities) != 1 {
		t.Fatal(err, rows, snapshot)
	}
	report, err := s.AdminReceiptReconciliation(ctx, actor, bo.ReconcileAll, 1)
	if err != nil || len(report.Totals) != 1 || report.Count != 3 || report.IssueCount != 0 || len(report.Items) != 3 {
		t.Fatal("multi-event receipt reconciliation", err, report)
	}
	sum := report.Totals[0]
	if sum.Internal.String() != "1" || !sum.External.Received.Equal(sum.External.Pending) || sum.External.Pending.Shift(-18).String() != snapshot.Liabilities[0].Quantity {
		t.Fatal("wrong original units or internal transfer", sum)
	}
	for _, item := range report.Items {
		filtered, more, _, err := s.AdminExceptionsByEvent(ctx, actor, bo.ExceptionReceipts, 1, false, item.EventIdx)
		if err != nil || !item.CanReview || more || len(filtered) != 1 || filtered[0].Position != item.Position || filtered[0].Idx != item.EventIdx {
			t.Fatal("wrong event in exception desk", err, filtered)
		}
	}
	total := snapshot.Liabilities[0]
	if total.Quantity != "1"+strings.Repeat("0", 37)+"1"+strings.Repeat("0", 21) || total.EventCount != 2 {
		t.Fatal("integer precision or treasury exclusion", total)
	}
	for _, r := range rows {
		if r.Sender == "treasury" && (r.LiabilityQuantity != "" || r.CanMatch) {
			t.Fatal("internal movement", r)
		}
	}
	// Cross a scan batch and a page boundary. Same symbol, different mint.
	mustExec(t, db, `INSERT INTO chain_transfer_event(transaction_id,event_kind,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
	  WITH RECURSIVE positions AS (SELECT 3 n UNION ALL SELECT n+1 FROM positions WHERE n<502)
	  SELECT 1,'evm_log',n,'base-sepolia:test-asset','','other',18,'from','outside','recipient','recipient','1' FROM positions`)
	last, err := s.AdminReceiptReconciliation(ctx, actor, bo.ReceiptPending, 11)
	if err != nil || last.Count != 502 || last.HasMore || len(last.Items) != 2 || len(last.Totals) != 2 || last.Totals[0].Mint != "other" || last.Totals[0].External.Received.String() != "500" || last.Items[1].Position != 0 {
		t.Fatal("wrong totals or page", last, err)
	}
}

func TestMerchantOverpayment(t *testing.T) {
	const name = "receipt_surplus"
	ctx, db, _, s, _ := settlementFixture(t, name, false)
	actor := reviewAdmin(t, db, s, testRun.Name("redis", name))
	for i, sample := range []string{"sol", "base-usdc", "tron-trx", "ton-collection-jetton"} {
		t.Run(sample, func(t *testing.T) {
			receipt := recordCollectionFixture(t, db, sample)
			a, q, key := collectionSetup(db, receipt)
			q.Key = fmt.Sprintf("split-%d", i)
			q.Purpose = chainreceipt.ReceiveMerchantPayment
			q.Atoms = "999"
			route := chainreceipt.SingleUseAddress
			if sample == "ton-collection-jetton" {
				route = chainreceipt.TONMemo
			}
			if err := a.Register(ctx, q.Network, q.Recipient, route); err != nil {
				t.Fatal(err)
			}
			if _, err := a.Open(ctx, q); err != nil {
				t.Fatal(err)
			}
			if route == chainreceipt.TONMemo {
				var fixture struct{ Collection chainreceipt.ReceiveRequest }
				raw, err := os.ReadFile("../../logic/chainreceipt/testdata/" + sample + ".json")
				if err != nil {
					t.Fatal(err)
				}
				if err = json.Unmarshal(raw, &fixture); err != nil {
					t.Fatal(err)
				}
				mustExec(t, db, "UPDATE chain_receive_request SET payment_reference=? WHERE request_key=?", fixture.Collection.Reference, q.Key)
			}
			mustExec(t, db, "UPDATE chain_receive_request SET opens_at=1,expires_at=4102444800 WHERE request_key=?", q.Key)
			if _, err := a.Match(ctx, key); !errors.Is(err, chainreceipt.ErrReceiveMismatch) {
				t.Fatalf("automatic attribution accepted overpayment: %v", err)
			}
			read := func() (bo.AdminException, string) {
				t.Helper()
				rows, _, snap, err := s.AdminExceptions(ctx, actor, bo.ExceptionReceipts, 1, false)
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range rows {
					if r.Signature == key.Signature {
						for _, balance := range snap.Liabilities {
							if balance.Network == q.Network && balance.AssetID == q.AssetID && balance.EventCount == 1 {
								return r, balance.Quantity
							}
						}
					}
				}
				t.Fatal("lost pending event", rows, snap.Liabilities)
				return bo.AdminException{}, ""
			}
			r, total := read()
			unit := func(v decimal.Decimal) string { return v.Shift(-int32(receipt.Event.Decimals)).String() }
			actual := decimal.RequireFromString(receipt.Event.Atoms)
			excess := actual.Sub(decimal.NewFromInt(999))
			if !r.CanAllocate || r.CanMatch || r.ExcessQuantity != unit(excess) || total != unit(actual) || r.LiabilityQuantity != total {
				t.Fatal("preview", r, total)
			}
			cmd := bo.ReceiptMatch{EventIdx: r.Idx, RequestIdx: r.RequestIdx, Signature: key.Signature, Reason: "checked merchant receipt"}
			if sample == "sol" {
				// Simulate an audit write failure after binding and inserting
				// the remainder. Both financial writes must roll back.
				mustExec(t, db, "ALTER TABLE backoffice_audit ADD CONSTRAINT ck_fail_audit CHECK (action<>'allocate_receipt' OR result<>'success')")
				if err := s.AllocateReceipt(ctx, actor, cmd); err == nil {
					t.Fatal("ignored audit failure")
				}
				mustExec(t, db, "ALTER TABLE backoffice_audit DROP CHECK ck_fail_audit")
				if again, amount := read(); !again.CanAllocate || amount != total {
					t.Fatal("partial allocation", again, amount)
				}
			}
			done := make(chan error, 2)
			for range 2 {
				go func() { done <- s.AllocateReceipt(ctx, actor, cmd) }()
			}
			for range 2 {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			if err := s.MatchReceipt(ctx, actor, cmd); err == nil {
				t.Fatal("ordinary match replayed as a split")
			}
			if _, err := a.Match(ctx, key); !errors.Is(err, chainreceipt.ErrReceiveMismatch) {
				t.Fatal("listener must remain exact", err)
			}
			found, err := a.Find(ctx, q.Key)
			if err != nil || found.Event == nil || *found.Event != key || found.Atoms != "999" || found.ExcessAtoms != excess.String() {
				t.Fatal("principal", found, err)
			}
			line := reconciledReceipt(t, ctx, s, actor, cmd.EventIdx)
			if line.RequestIdx != cmd.RequestIdx || line.Amounts.Allocated.String() != "999" || !line.Amounts.Pending.Equal(excess) || !line.Amounts.Reserved.IsZero() {
				t.Fatal("split reconciliation", line)
			}
			rest, pending := read()
			if rest.CanAllocate || rest.CanMatch || rest.Quantity != unit(actual) || rest.AllocatedQuantity != unit(decimal.NewFromInt(999)) || rest.LiabilityQuantity != unit(excess) || pending != rest.LiabilityQuantity || len(rest.Issues) != 1 || rest.Issues[0] != bo.IssueSurplus {
				t.Fatal("surplus", rest, pending)
			}
		})
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM ledger_voucher").Scan(&count); err != nil || count != 0 {
		t.Fatal("USD posting during split", count, err)
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action='allocate_receipt' AND result='success'").Scan(&count); err != nil || count != 4 {
		t.Fatal("duplicate allocation", count, err)
	}
	// Do not hide a missing unit or repair it while reading the report.
	mustExec(t, db, "UPDATE chain_receive_request SET amount_atoms='998' WHERE request_key='split-0'")
	for range 2 {
		report, err := s.AdminReceiptReconciliation(ctx, actor, bo.ReceiptIssues, 1)
		if err != nil || len(report.Totals) != 4 || report.IssueCount != 1 || len(report.Items) != 1 || report.Items[0].Amounts.Difference.String() != "1" || len(report.Items[0].Issues) != 1 || report.Items[0].Issues[0] != bo.ReceiptAmountMismatch {
			t.Fatal("missing unit not reported", report, err)
		}
	}
	if _, err := db.Exec("UPDATE chain_receive_request SET matched_event_id=NULL"); err == nil {
		t.Fatal("orphaned surplus")
	}
}

func TestMerchantOverpaymentMigration(t *testing.T) {
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "surplus_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, version := range []uint{130, 131, 130, 131} {
		if err := m.Migrate(version); err != nil {
			t.Fatal(version, err)
		}
	}

	receipt := recordCollectionFixture(t, db, "sol")
	a, q, _ := collectionSetup(db, receipt)
	q.Purpose, q.Atoms = chainreceipt.ReceiveMerchantPayment, "999"
	if err := a.Register(ctx, q.Network, q.Recipient, chainreceipt.SingleUseAddress); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Open(ctx, q); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "UPDATE chain_receive_request SET matched_event_id=(SELECT id FROM chain_transfer_event)")
	mustExec(t, db, "INSERT INTO chain_receipt_surplus (event_id,excess_atoms) SELECT id,'1' FROM chain_transfer_event")
	for _, version := range []uint{143, 142} {
		if err := m.Migrate(version); err != nil {
			t.Fatal("upgrade or restore original split", version, err)
		}
		if _, err = db.Exec("UPDATE chain_receive_request SET matched_event_id=NULL"); err == nil {
			t.Fatal("lost original split binding", version)
		}
	}
	if err := m.Migrate(130); err == nil || !strings.Contains(err.Error(), "ck_no_receipt_surplus") {
		t.Fatal("expected surplus downgrade guard", err)
	}
	var pending string
	if err := db.QueryRow("SELECT excess_atoms FROM chain_receipt_surplus").Scan(&pending); err != nil || pending != "1" {
		t.Fatal("lost remainder on downgrade", pending, err)
	}
}

func TestUnappliedRefundMigration(t *testing.T) {
	checkWholeRefundMigration(t, 143, chainreceipt.RefundLate, "ck_only_split")
}

func TestUnderpaymentRefundMigration(t *testing.T) {
	checkWholeRefundMigration(t, 147, chainreceipt.RefundUnderpaid, "ck_receipt_surplus_source")
}

func checkWholeRefundMigration(t *testing.T, version uint, reason, constraint string) {
	t.Helper()
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "guard_"+reason)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, target := range []uint{version, version - 1, version} {
		if err = m.Migrate(target); err != nil {
			t.Fatal(target, err)
		}
	}
	receipt := recordCollectionFixture(t, db, "sol")
	a, q, _ := collectionSetup(db, receipt)
	q.Purpose = chainreceipt.ReceiveMerchantPayment
	if err = a.Register(ctx, q.Network, q.Recipient, chainreceipt.SingleUseAddress); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Open(ctx, q); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO chain_receipt_surplus(event_id,excess_atoms,refund_request_id,return_kind)
 SELECT e.id,e.amount_atoms,c.id,? FROM chain_transfer_event e CROSS JOIN chain_receive_request c`, reason)
	if err = m.Migrate(version - 1); err == nil || !strings.Contains(err.Error(), constraint) {
		t.Fatal("unsafe downgrade", err)
	}
	var kind string
	if err = db.QueryRow("SELECT return_kind FROM chain_receipt_surplus").Scan(&kind); err != nil || kind != reason {
		t.Fatal("lost refund", kind, err)
	}
}

func TestSolSupplementMigration(t *testing.T) {
	for _, test := range []string{"sol", "base", "ton"} {
		t.Run(test, func(t *testing.T) { checkSupplementMigration(t, test) })
	}
}

func checkSupplementMigration(t *testing.T, network string) {
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "supplement_"+network)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, version := range []uint{139, 140, 139, 140} {
		if err := m.Migrate(version); err != nil {
			t.Fatal(version, err)
		}
	}
	receipt := recordCollectionFixture(t, db, "sol")
	a, q, _ := collectionSetup(db, receipt)
	q.Purpose, q.Atoms = chainreceipt.ReceiveMerchantPayment, "2000"
	if err := a.Register(ctx, q.Network, q.Recipient, chainreceipt.SingleUseAddress); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Open(ctx, q); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
 SELECT network,'supplement',slot+1,fee_payer,fee_atoms,fingerprint,evidence_json FROM chain_observed_transaction`)
	mustExec(t, db, `INSERT INTO chain_transfer_event(transaction_id,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
 SELECT t.id,e.instruction_index,e.asset_id,e.program_id,e.mint,e.decimals,e.source_account,e.source_owner,e.recipient_account,e.recipient_owner,e.amount_atoms
 FROM chain_transfer_event e JOIN chain_observed_transaction t ON t.signature='supplement'`)
	mustExec(t, db, `INSERT INTO chain_sol_supplement (request_id,first_event_id,second_event_id,first_revision,second_revision,proposal_idx)
 SELECT (SELECT id FROM chain_receive_request),MIN(id),MAX(id),0,0,REPEAT('a',32) FROM chain_transfer_event`)
	if err := m.Migrate(141); err != nil {
		t.Fatal(err)
	}
	var chain string
	if err := db.QueryRow("SELECT network FROM chain_receipt_supplement WHERE confirmed_at IS NULL").Scan(&chain); err != nil || chain != chainassets.SolanaDevnet {
		t.Fatal(chain, err)
	}
	if network == "base" {
		mustExec(t, db, "UPDATE chain_receipt_supplement SET network=?", chainassets.BaseSepolia)
	}
	if err := m.Migrate(142); err != nil {
		t.Fatal(err)
	}
	if network == "ton" {
		mustExec(t, db, "UPDATE chain_receipt_supplement SET network=?", chainassets.TONTestnet)
		if err := m.Migrate(141); err == nil || !strings.Contains(err.Error(), "ck_no_ton_supplement") {
			t.Fatal("missing TON rollback guard", err)
		}
		if err := db.QueryRow("SELECT network FROM chain_receipt_supplement").Scan(&chain); err != nil || chain != chainassets.TONTestnet {
			t.Fatal("lost pending TON proposal", chain, err)
		}
		return
	}
	if err := m.Migrate(141); err != nil {
		t.Fatal(err)
	}
	if network == "base" {
		if err := m.Migrate(140); err == nil || !strings.Contains(err.Error(), "ck_no_base_supplement") {
			t.Fatal("Base proposal must prevent downgrade", err)
		}
		if err := db.QueryRow("SELECT network FROM chain_receipt_supplement").Scan(&chain); err != nil || chain != chainassets.BaseSepolia {
			t.Fatal("lost Base proposal", chain, err)
		}
		return
	}
	if err := m.Migrate(140); err != nil {
		t.Fatal(err)
	}
	if err := m.Migrate(139); err == nil || !strings.Contains(err.Error(), "ck_no_sol_supplement") {
		t.Fatal("expected supplement downgrade guard", err)
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM chain_sol_supplement WHERE confirmed_at IS NULL").Scan(&count); err != nil || count != 1 {
		t.Fatal("lost pending proposal", count, err)
	}
}
