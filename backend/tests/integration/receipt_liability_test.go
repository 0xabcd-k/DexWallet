//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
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
	total := snapshot.Liabilities[0]
	if total.Quantity != "1"+strings.Repeat("0", 37)+"1"+strings.Repeat("0", 21) || total.EventCount != 2 {
		t.Fatal("integer precision or treasury exclusion", total)
	}
	for _, r := range rows {
		if r.Sender == "treasury" && (r.LiabilityQuantity != "" || r.CanMatch) {
			t.Fatal("internal movement", r)
		}
	}
}
