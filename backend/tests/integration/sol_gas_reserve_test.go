//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Exercise the post-crash fee review for a third-party deposit. The payee
// has no USD account and must never finance the payer's failed transaction.
func TestSolGasReserveRecovery(t *testing.T) {
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "sol_reserve")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, version := range []uint{74, 73, 74} {
		if err = m.Migrate(version); err != nil {
			t.Fatal("empty schema migration", version, err)
		}
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer'),(2,'beneficiary')")
	mustExec(t, db, "INSERT INTO user_account(user_id,kind,balance) VALUES(1,'usd_balance',0.02)")
	runner := transaction.New(db)
	ledger := account.New(accounts.NewUserAccountModel(sqlx.NewSqlConnFromDB(db)))
	for i, outcome := range []string{deposit.SolGasNotExecuted, deposit.SolGasPlatformFault, "legacy"} {
		idx := fmt.Sprintf("%032x", i+1)
		q := chainassets.DepositPreview{QuoteIdx: idx, SolOrderIdx: idx, AssetID: chainassets.SolanaDevnetUSDC, GasAssetID: chainassets.SolanaDevnetSOL, EstimatedGas: "0.00001", MaxGas: "0.00001", GasUSDPerCoin: "2400", GasUSD: "0.024", MessageSHA256: fmt.Sprintf("%064x", i+1), Beneficiary: &chainassets.DepositBeneficiary{UserID: 2}}
		if outcome != "legacy" {
			if err := deposit.OfferSolGasReserve(ctx, ledger, 1, &q); err != nil || q.SolFailureFeeCapUSD != "0.02" || q.FeeFundingPending {
				t.Fatal("payer deposit quote", err)
			}
		}
		snapshot, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at) VALUES(?,1,?,TIMESTAMPADD(MINUTE,1,UTC_TIMESTAMP(3)))", idx, snapshot)
		mustExec(t, db, "INSERT INTO sol_deposit_order(id,quote_idx,order_idx,asset_id,message_base64,message_sha256,last_valid_height,review_after,user_signature,accepted_at) VALUES(?,?,?,?, 'signed-message',?,124,UTC_TIMESTAMP(3),'payer-signature',UTC_TIMESTAMP(3))", i+1, idx, idx, q.AssetID, q.MessageSHA256)
		err = runner.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
			return deposit.ReserveSolGas(ctx, session, ledger, 1, int64(i+1), q, q.SolFailureFeeCapUSD)
		})
		if err != nil {
			t.Fatal(err)
		}
		signature := fmt.Sprintf("original-%d", i)
		if outcome == deposit.SolGasNotExecuted {
			mustExec(t, db, "UPDATE sol_deposit_order SET execution_state='review' WHERE quote_idx=?", idx)
			for range 2 {
				if err = deposit.ResolveSolGas(ctx, runner, ledger, idx, "", "", ""); err != nil {
					t.Fatal(err)
				}
			}
		} else {
			mustExec(t, db, "UPDATE sol_deposit_order SET execution_state='review',sponsor_policy='devnet-sol-single-order-v1',tx_signature=? WHERE quote_idx=?", signature, idx)
			if err = deposit.ResolveSolGas(ctx, runner, ledger, idx, "", "", ""); !errors.Is(err, deposit.ErrSolNotFinalized) {
				t.Fatal("ambiguous signature resolved", err)
			}
			mustExec(t, db, "UPDATE sol_deposit_order SET execution_state='failed',actual_lamports_fee=10000,finalized_slot=125 WHERE quote_idx=?", idx)
			review := func() error {
				return deposit.ResolveSolGas(ctx, runner, ledger, idx, signature, deposit.SolGasPlatformFault, "platform sent an obsolete request")
			}
			if outcome == "legacy" {
				if err = review(); err == nil {
					t.Fatal("historical order accepted a new fee decision")
				}
				continue
			}
			results := make(chan error, 2)
			for range cap(results) {
				go func() { results <- review() }()
			}
			for range cap(results) {
				if err = <-results; err != nil {
					t.Fatal(err)
				}
			}
		}
		var available, held, charge, result string
		err = db.QueryRow("SELECT CAST(balance AS DECIMAL(20,2)),CAST(held_balance AS DECIMAL(20,2)),failure_fee_charged_usd,failure_fee_outcome FROM user_account JOIN sol_deposit_order ON quote_idx=? WHERE user_id=1 AND kind='usd_balance'", idx).Scan(&available, &held, &charge, &result)
		if err != nil || available != "0.02" || held != "0.00" || charge != "0.00" || result != outcome {
			t.Fatal(outcome, available, held, charge, result, err)
		}
	}
	var payeeRows, holds int
	err = db.QueryRow("SELECT (SELECT COUNT(*) FROM user_account WHERE user_id=2),(SELECT COUNT(*) FROM account_hold WHERE business_type='sol_gas_fee')").Scan(&payeeRows, &holds)
	if err != nil || payeeRows != 0 || holds != 2 {
		t.Fatal(payeeRows, holds, err)
	}
	if err = m.Migrate(73); err == nil || !strings.Contains(err.Error(), "sol_gas_quote_rollback_guard") {
		t.Fatal("downgrade must preserve the accepted grant and ledger holds", err)
	}

}
