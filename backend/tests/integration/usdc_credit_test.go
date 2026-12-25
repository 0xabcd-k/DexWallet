//go:build integration

package integration

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Historical Devnet samples were signed with this test account's public idx.
const devnetBeneficiaryUserIdx = "01234567890123456"

func devnetBeneficiaryIdx(id int64) (string, error) {
	if id != 2 {
		return "", errors.New("unknown Devnet fixture beneficiary")
	}
	return devnetBeneficiaryUserIdx, nil
}

// Recover self and beneficiary orders together after a restart, without a signer.
func TestSPLDepositCreditRecovery(t *testing.T) {
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "spl_credit")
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
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'devnet'),(2,'beneficiary')")
	conn := sqlx.NewSqlConnFromDB(db)
	ledger := account.New(accounts.NewUserAccountModel(conn))
	tx := transaction.New(db)
	assetByOrder := make(map[string]string)
	selfOrders, beneficiaryOrders := map[string]account.Action{}, map[string]account.Action{}
	for _, tc := range []struct {
		name    string
		funding int64
		action  account.Action
	}{
		{"usdc-self-deposit-create", 1488440, deposit.ActionCreditUSDC},
		{"usdc-self-deposit-existing", 0, deposit.ActionCreditUSDC},
		{"usdc-beneficiary-deposit-create", 1488440, deposit.ActionCreditUSDC},
		{"usdc-beneficiary-deposit-existing", 0, deposit.ActionCreditUSDC},
		{"test-usdt-self-deposit-create", 1488440, deposit.ActionCreditTestUSDT},
		{"test-usdt-self-deposit-existing", 0, deposit.ActionCreditTestUSDT},
		{"test-usdt-beneficiary-deposit-create", 1488440, deposit.ActionCreditTestUSDT},
		{"test-usdt-beneficiary-deposit-existing", 0, deposit.ActionCreditTestUSDT},
	} {
		var f struct {
			Quote       chainassets.DepositPreview
			Signature   string
			Transaction struct {
				Slot        int64
				Transaction []string
			}
		}
		raw, err := os.ReadFile("../../logic/chainassets/testdata/" + tc.name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		q := f.Quote
		snapshot, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := base64.StdEncoding.DecodeString(f.Transaction.Transaction[0])
		if err != nil {
			t.Fatal(err)
		}
		at := time.UnixMilli(q.QuotedAt).UTC()
		mustExec(t, db, `INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)`, q.QuoteIdx, snapshot, time.UnixMilli(q.ExpiresAt).UTC(), at)
		mustExec(t, db, `INSERT INTO sol_deposit_order(asset_id,quote_idx,order_idx,message_base64,message_sha256,last_valid_height,review_after,user_signature,accepted_at,execution_state,sponsor_policy,tx_signature,actual_lamports_fee,actual_funding_lamports,finalized_slot)
    VALUES(?,?,?,?,?,?,?,?,?,'finalized','devnet-sol-single-order-v1',?,10000,?,?)`, q.AssetID, q.QuoteIdx, q.SolOrderIdx, q.SolMessage, q.MessageSHA256, q.SolLastValidHeight, time.UnixMilli(q.SolReviewAt).UTC(), base58.Encode(wire[65:129]), at, f.Signature, tc.funding, f.Transaction.Slot)
		order, err := deposit.CreditSol(ctx, tx, ledger, q.QuoteIdx, devnetBeneficiaryIdx)
		if err != nil {
			t.Fatal(err)
		}
		replay, err := deposit.CreditSol(ctx, tx, ledger, q.QuoteIdx, devnetBeneficiaryIdx)
		if err != nil || !order.CreditVoucherId.Valid || replay.CreditVoucherId != order.CreditVoucherId {
			t.Fatal("replayed token credit", err)
		}
		assetByOrder[q.SolOrderIdx] = q.AssetID
		if q.Beneficiary != nil {
			beneficiaryOrders[q.SolOrderIdx] = tc.action
		} else {
			selfOrders[q.SolOrderIdx] = tc.action
		}
	}
	checkBills := func(userID int64, balance string, orders map[string]account.Action) {
		t.Helper()
		page, err := ledger.Entries(ctx, userID, accounts.KindUSD, 0, 10)
		if err != nil || len(page.Entries) == 0 || len(page.Entries) != len(orders) || page.Entries[0].BalanceAfter.StringFixed(2) != balance {
			t.Fatal("USD statement", page, err)
		}
		for _, e := range page.Entries {
			action, ok := orders[e.DepositOrderIdx]
			if !ok || e.Amount.StringFixed(2) != "0.01" || e.Action != string(action) {
				t.Fatal("unexpected token credit", e)
			}
			if e.DepositAssetID != assetByOrder[e.DepositOrderIdx] || e.DepositSelfFunded != (userID == 1) {
				t.Fatal("wrong SPL asset or funding source", e)
			}
			delete(orders, e.DepositOrderIdx)
		}
	}
	orders := deposit.NewSolOrders(conn, nil, nil, tx, nil, nil)
	for _, history := range []struct {
		tokens, fixtures bool
		want             int
	}{
		{false, false, 0}, {false, true, 0}, {true, false, 2}, {true, true, 4},
	} {
		rows, _, err := orders.BeneficiaryPayments(ctx, 1, "", history.tokens, history.fixtures)
		if err != nil || len(rows) != history.want {
			t.Fatalf("payer history tokens=%t fixtures=%t: %d rows, %v", history.tokens, history.fixtures, len(rows), err)
		}
		for _, r := range rows {
			if !history.fixtures && r.AssetID != chainassets.SolanaDevnetUSDC {
				t.Fatal("unexpected asset for legacy client", r.AssetID)
			}
		}
	}
	checkBills(1, "0.04", selfOrders)
	checkBills(2, "0.04", beneficiaryOrders)
	if err = m.Migrate(41); err == nil || !strings.Contains(err.Error(), "sol_test_usdt_rollback_guard") {
		t.Fatal("downgrade did not protect fixture orders", err)
	}
}
