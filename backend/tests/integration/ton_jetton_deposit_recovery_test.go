//go:build integration

package integration

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func TestTONJettonDepositRecovery(t *testing.T) {
	t.Run("legacy", func(t *testing.T) { testTONJettonRecovery(t, "ton-self-deposit-jetton", "legacy") })
	t.Run("split", func(t *testing.T) { testTONJettonRecovery(t, "ton-self-deposit-jetton", "split") })
}

func TestTONJettonBeneficiaryDepositRecovery(t *testing.T) {
	t.Run("credit", func(t *testing.T) { testTONJettonRecovery(t, "ton-jetton-beneficiary-deposit", "credit") })
	t.Run("skipped", func(t *testing.T) { testTONJettonRecovery(t, "ton-jetton-beneficiary-deposit", "skipped") })
	t.Run("gross fee changed after broadcast", func(t *testing.T) { testTONJettonRecovery(t, "ton-jetton-beneficiary-deposit", "gross_fee_changed") })
}

func testTONJettonRecovery(t *testing.T, fixture, variant string) {
	forOther := fixture == "ton-jetton-beneficiary-deposit"
	split := variant == "split"
	data, err := os.ReadFile("../../logic/chainreceipt/testdata/" + fixture + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var proof tonDepositProof
	if err = json.Unmarshal(data, &proof); err != nil {
		t.Fatal(err)
	}
	q := proof.Quote
	q.TON.SeparatePlatformStorage = split
	user, _ := hex.DecodeString(proof.UserSignature)
	platform, _ := hex.DecodeString(proof.PlatformSignature)
	relay, err := q.TONRelay(user, platform)
	if err != nil {
		t.Fatal(err)
	}
	receipt, fee, costs, err := chainreceipt.VerifyTONJettonDeposit(proof.Evidence, relay)
	label := "jetton_credit"
	creditUser := int64(1)
	atoms, total := "17640", int64(3643213)
	expected := chainreceipt.TONJettonCosts{Excess: 47758913, Surplus: 2526573, Reserve: 6283, SenderPaid: 75086}
	if forOther {
		label = "jetton_other"
		creditUser = 2
		atoms, total = "17456", 3553306
		expected = chainreceipt.TONJettonCosts{Excess: 47783160, Surplus: 2526619, Reserve: 0, SenderPaid: 3235}
		if q.Beneficiary == nil || q.Beneficiary.UserID != creditUser {
			t.Fatal("unexpected quoted beneficiary")
		}
		for _, b := range []*chainassets.DepositBeneficiary{nil, {UserID: 3, Idx: "09876543210987654"}} {
			changed := q
			changed.Beneficiary = b
			if _, e := changed.BindTONDeposit(proof.UserSignature, proof.OrderSignature); e == nil {
				t.Fatal("signature accepted for a different beneficiary")
			}
		}
	}
	if err != nil || receipt.Event.Atoms != atoms || fee.Int64() != total || costs == nil || *costs != expected {
		t.Fatal("actual TON fees and token amounts", err, costs)
	}
	if forOther {
		review := relay
		review.SeparatePlatformStorage = true
		split, networkFee, parts, err := chainreceipt.VerifyTONJettonDeposit(proof.Evidence, review)
		if err != nil || split.PlatformStorageNano != 3281 || parts.SenderPaid != 3235 || networkFee.Int64()-split.PlatformStorageNano-parts.SenderPaid != 3546790 {
			t.Fatal("beneficiary Jetton fees after platform storage and wallet payment", err, split.PlatformStorageNano, parts, networkFee)
		}
	}
	ctx := context.Background()
	if split {
		label += "_split"
	}
	if variant == "gross_fee_changed" {
		// Lab gross terms preserve the archived 17,456 token atoms at this test FX.
		// The sender wallet actually paid one nanoTON more than this simulated quote.
		q.GrossUSD, q.USDPerCoin, q.EstimatedSenderPaidGas = "0.02", "1.14535", "0.000003234"
		if _, err := q.ReceivedDepositUSD(decimal.RequireFromString(q.PayQuantity), decimal.RequireFromString(q.USDPerCoin)); err != nil {
			t.Fatal(err)
		}
		label += "_gross"
	}
	if variant == "skipped" {
		label += "_skipped"
	}
	name, dsn, db, err := testRun.NewDatabase(ctx, label)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Up(); err != nil {
		t.Fatal(err)
	}
	conn := sqlx.NewSqlConnFromDB(db)
	runner := transaction.New(db)
	ledger := account.New(accounts.NewUserAccountModel(conn))
	history := &tonDepositHistory{hash: relay.DispatchHash, evidence: proof.Evidence}
	worker := deposit.NewTonExecution(conn, runner, ledger, history)
	step := func() error { _, err := worker.Step(ctx, q.QuoteIdx, deposit.TonBudget{}, nil); return err }
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES (1,'jetton'),(2,'merchant')")
	at := time.UnixMilli(q.QuotedAt).UTC()
	snapshot, _ := json.Marshal(q)
	mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)", q.QuoteIdx, snapshot, time.UnixMilli(q.ExpiresAt).UTC(), at)
	mustExec(t, db, "INSERT INTO ton_deposit_order(quote_idx,auth_hash,jetton_payment_key,user_signature,order_signature,accepted_at,state,platform_signature,dispatch_hash) VALUES(?,?,?,?,?,?,'signed',?,?)", q.QuoteIdx, relay.AuthHash, chainassets.TONJettonPaymentKey(relay.Sender, relay.Jetton.PaymentHash), proof.UserSignature, proof.OrderSignature, at, proof.PlatformSignature, relay.DispatchHash)
	if variant == "skipped" {
		checkSkippedDeposit(t, db, proof, relay, worker, history, ledger, "Py/g1TRJKQwAIT5fXEiqaC4LVNEOKygkjuVX8w12xZ4=")
		return
	}
	if variant == "gross_fee_changed" {
		for range 2 {
			row, err := worker.Step(ctx, q.QuoteIdx, deposit.TonBudget{}, nil)
			if err != nil || row.State != deposit.TonReview || row.ReceiveHash.String != receipt.Transaction.Signature || !row.JettonSenderFeeNano.Valid || row.JettonSenderFeeNano.Int64 != costs.SenderPaid || row.CreditVoucherId.Valid || row.CreditedUsd.Valid {
				t.Fatal("gross order with changed wallet fee", row, err)
			}
		}
		for _, id := range []int64{1, creditUser} {
			page, err := ledger.Entries(ctx, id, accounts.KindUSD, 0, 2)
			if err != nil || len(page.Entries) != 0 {
				t.Fatal("unexpected USD entry after fee change", id, page, err)
			}
		}
		return
	}
	// The normal receipt listener sees the same internal_transfer before the relay executor.
	var trace struct {
		Traces []struct{ Transactions map[string]json.RawMessage }
	}
	if err = json.Unmarshal(proof.Evidence.Trace, &trace); err != nil {
		t.Fatal(err)
	}
	for _, raw := range trace.Traces[0].Transactions {
		var tx struct{ Account string }
		if err = json.Unmarshal(raw, &tx); err != nil {
			t.Fatal(err)
		}
		one, _ := json.Marshal(map[string][]json.RawMessage{"transactions": {raw}})
		switch strings.ToLower(tx.Account) {
		case relay.Jetton.SenderWallet:
			history.evidence.Parent = one
		case relay.Jetton.ReceiverWallet:
			history.evidence.Transaction = one
		}
	}
	req := chainreceipt.TONRequest{Network: chainassets.TONTestnet, Hash: receipt.Transaction.Signature, AssetID: q.AssetID, Recipient: relay.Recipient, Atoms: relay.Atoms.String()}
	if _, err = chainreceipt.NewTON(conn, runner, history).Record(ctx, req); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO chain_receive_address(id,network,owner,route) VALUES(1,?,?,'single_use')", chainassets.TONTestnet, relay.Recipient)
	mustExec(t, db, "INSERT INTO chain_receive_request(request_key,address_id,payment_reference,purpose,beneficiary_id,payer_owner,asset_id,amount_atoms,opens_at,expires_at) VALUES('merchant',1,'','merchant_payment',2,?,?,?,1,4102444800)", relay.Sender, q.AssetID, req.Atoms)
	if _, err = chainreceipt.NewAttribution(conn, nil).Match(ctx, chainreceipt.EventKey{Network: req.Network, Signature: req.Hash, Kind: chainreceipt.TONJetton}); !errors.Is(err, chainreceipt.ErrReceiveConflict) {
		t.Fatal("merchant claimed test Jetton deposit", err)
	}
	mustExec(t, db, "UPDATE chain_receive_request SET matched_event_id=(SELECT id FROM chain_transfer_event LIMIT 1)")
	if err = step(); !errors.Is(err, chainreceipt.ErrReceiveConflict) {
		t.Fatal("claimed a merchant event", err)
	}
	mustExec(t, db, "UPDATE chain_receive_request SET matched_event_id=NULL")
	history.evidence.Trace = nil
	if row, e := worker.Step(ctx, q.QuoteIdx, deposit.TonBudget{}, nil); e != nil || row.CreditVoucherId.Valid {
		t.Fatal("partial Jetton proof", e)
	}
	history.evidence = proof.Evidence
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- step() }()
	}
	for range 2 {
		if err = <-done; err != nil {
			t.Fatal(err)
		}
	}
	row, err := worker.Step(ctx, q.QuoteIdx, deposit.TonBudget{}, nil)
	if err != nil || row.State != deposit.TonCredited || row.ActualFeeNano.Int64 != fee.Int64() || row.JettonSenderFeeNano.Int64 != costs.SenderPaid || row.RelaySurplusNano.Int64 != costs.Surplus || row.JettonExcessNano.Int64 != costs.Excess || row.JettonReserveNano.Int64 != costs.Reserve {
		t.Fatal("replayed Jetton funds", row, err)
	}
	if row.PlatformStorageNano.Valid != split || (split && row.PlatformStorageNano.Int64 != 21291) {
		t.Fatal("stored platform storage", row.PlatformStorageNano)
	}
	if forOther {
		quotes := deposit.NewConfirmations(conn, nil, "")
		orders := deposit.NewTonOrders(conn, quotes, nil, nil, nil, ledger)
		payer, e := ledger.Entries(ctx, 1, accounts.KindUSD, 0, 2)
		if e != nil || len(payer.Entries) != 0 {
			t.Fatal("payer statement", e)
		}
		history, _, e := orders.BeneficiaryPayments(ctx, 1, "", true)
		if e != nil || len(history) != 1 || history[0].AssetID != q.AssetID || history[0].BeneficiaryIdx != q.Beneficiary.Idx || history[0].PayQuantity != q.PayQuantity {
			t.Fatal("Jetton payment history", e)
		}
		legacy, _, e := orders.BeneficiaryPayments(ctx, 1, "", false)
		if e != nil || len(legacy) != 0 {
			t.Fatal("Jetton leaked into native history", e)
		}
		next, _, e := orders.BeneficiaryPayments(ctx, 1, q.QuoteIdx, true)
		if e != nil || len(next) != 0 {
			t.Fatal("repeated page", e)
		}
		other, _, e := orders.BeneficiaryPayments(ctx, creditUser, "", true)
		if e != nil || len(other) != 0 {
			t.Fatal("foreign payer history", e)
		}
		if _, e = orders.Get(ctx, creditUser, q.QuoteIdx); e == nil {
			t.Fatal("beneficiary accessed payer order")
		}
	}
	page, err := ledger.Entries(ctx, creditUser, accounts.KindUSD, 0, 2)
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Action != "credit_ton_test_usdt" || page.Entries[0].DepositOrderIdx != q.QuoteIdx || page.Entries[0].BalanceAfter.StringFixed(2) != "0.01" {
		t.Fatal("incorrect Jetton statement", page, err)
	}
	if q.Beneficiary == nil {
		checkRecoveredUSD(t, db, ledger, q, "0.01")
	}
	if row := page.Entries[0]; row.DepositAssetID != q.AssetID || row.DepositSelfFunded != (q.Beneficiary == nil) {
		t.Fatalf("wrong deposit asset or funding source: %+v", row)
	}
	guard := "ton_jetton_deposit_rollback_guard"
	if split {
		guard = "ton_storage_rollback_guard"
	}
	if err = m.Migrate(47); err == nil || !strings.Contains(err.Error(), guard) {
		t.Fatal("discarded Jetton order", err)
	}
}
