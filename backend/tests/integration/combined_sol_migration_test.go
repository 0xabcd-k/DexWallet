//go:build integration

package integration

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func TestCombinedSolReserveMigration(t *testing.T) {
	for _, target := range []uint{84, 85, 86, 87, 88, 90} {
		name := fmt.Sprintf("to_%d", target)
		t.Run(name, func(t *testing.T) { checkCombinedDowngrade(t, target, name, false) })
	}
	t.Run("consent", func(t *testing.T) { checkCombinedDowngrade(t, 88, "consent", true) })
}

func checkCombinedDowngrade(t *testing.T, target uint, nameSuffix string, consent bool) {
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "combined_sol_upgrade_"+nameSuffix)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(84); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	mustExec(t, db, "INSERT INTO merchant_user(email,password_hash) VALUES('shop@example.test','unused')")
	mustExec(t, db, "INSERT INTO merchant_enterprise(main_account_id) VALUES(1)")
	mustExec(t, db, "INSERT INTO merchant_profile(enterprise_id,state,revision,details_json) VALUES(1,'active',1,'{}')")
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
 VALUES(1,'legacy','Shop','Book',10,15,'combined',?,'https://example.test','open',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE)`, strings.Repeat("a", 32))
	for _, v := range []uint{85, 84, 85} {
		if err = m.Migrate(v); err != nil {
			t.Fatal(err)
		}
		var n int
		if err = db.QueryRow("SELECT COUNT(*) FROM merchant_order WHERE order_no='legacy' AND state='open' AND amount_usd=10").Scan(&n); err != nil || n != 1 {
			t.Fatal(n, err)
		}
	}
	mustExec(t, db, "INSERT INTO user_account(user_id,kind,balance) VALUES(1,'usd_balance',3.00)")
	mustExec(t, db, `INSERT INTO merchant_combined_sol_quote(id,quote_idx,order_id,payer_id,balance_usd,failure_cap_usd,snapshot_json,state,expires_at)
 VALUES(1,?,1,1,3,0,'{}','offered',UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE)`, strings.Repeat("b", 32))
	accounts := account.New(am.NewUserAccountModel(sqlx.NewSqlConnFromDB(db)))
	err = transaction.New(db).TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		id, err := accounts.Hold(ctx, tx, account.HoldRequest{UserID: 1, BusinessID: 1, BusinessType: account.BusinessCombinedSolPrincipal, Amount: decimal.NewFromInt(3)})
		if err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE merchant_combined_sol_quote SET state='reserved_unsigned',reserved_at=UTC_TIMESTAMP(3),principal_hold_id=? WHERE id=1", id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	guard := "combined_sol_rollback_guard"
	if target == 85 {
		for _, v := range []uint{86, 85, 86} {
			if err = m.Migrate(v); err != nil {
				t.Fatal(err)
			}
		}
		mustExec(t, db, "UPDATE merchant_combined_sol_quote SET state='accepted' WHERE id=1")
		guard = "ck_combined_sol_lifecycle"
	}
	if target == 86 {
		for _, v := range []uint{86, 87, 86, 87} {
			if err = m.Migrate(v); err != nil {
				t.Fatal(err)
			}
		}
		mustExec(t, db, "UPDATE merchant_combined_sol_quote SET state='accepted',expiry_scan_json='{}' WHERE id=1")
		guard = "combined_expiry_rollback_guard"
	}
	if target >= 87 {
		const collector = "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5"
		mustExec(t, db, "UPDATE merchant_combined_sol_quote SET snapshot_json=JSON_OBJECT('Recipient',?) WHERE id=1", collector)
		for _, v := range []uint{88, 87, 88} {
			if err = m.Migrate(v); err != nil {
				t.Fatal(err)
			}
		}
		var restored bool
		if err = db.QueryRow("SELECT EXISTS(SELECT 1 FROM merchant_combined_sol_collector w JOIN merchant_combined_sol_quote q ON q.reserved_at=w.first_reserved_at WHERE w.owner=? AND q.id=1)", collector).Scan(&restored); err != nil || !restored {
			t.Fatal("legacy collection wallet missing after upgrade", err)
		}
		mustExec(t, db, `INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json) VALUES('solana-devnet','migration-fixture',1,'source','5000',REPEAT('a',64),'{}')`)
		mustExec(t, db, `INSERT INTO chain_transfer_event(transaction_id,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms) VALUES(1,0,'solana-devnet:sol','system','',9,'src','src','dst','dst','100000')`)
		mustExec(t, db, "INSERT INTO merchant_combined_sol_return(event_id,attempt_id,eligibility) VALUES(1,1,'timing_review')")
		guard = "combined_return_rollback_guard"
	}
	if target == 88 {
		mustExec(t, db, `INSERT INTO solana_payout(request_key,sender,recipient,lamports,blockhash,last_valid_height,message_hash,signature,state)
            VALUES('combined-sol-return:1','treasury','original-wallet','100000','hash',500,REPEAT('f',64),REPEAT('1',64),'signed')`)
		mustExec(t, db, `UPDATE merchant_combined_sol_return SET eligibility='verified',responsibility='platform',reviewed_by='ops',review_reason='fixture',reviewed_at=UTC_TIMESTAMP(3),payout_id=1 WHERE id=1`)
		for _, v := range []uint{89, 88, 89} {
			if err = m.Migrate(v); err != nil {
				t.Fatal(err)
			}
		}
		var restored bool
		if err = db.QueryRow("SELECT EXISTS(SELECT 1 FROM merchant_sol_return_attempt WHERE return_id=1 AND payout_id=1 AND blockhash_slot=0 AND outcome='pending')").Scan(&restored); err != nil || !restored {
			t.Fatal("lost legacy refund linkage", err)
		}
		if consent {
			mustExec(t, db, `UPDATE merchant_combined_sol_return SET responsibility='payer',fee_rule='cumulative_v1',fee_quote_idx=REPEAT('c',32),
            usd_per_sol=100,fee_cap_lamports=5000,fee_cap_usd=0,quote_expires_at=UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE,authorized_at=UTC_TIMESTAMP(3) WHERE id=1`)
			guard = "sol_return_consent_guard"
		} else {
			mustExec(t, db, `UPDATE merchant_sol_return_attempt SET outcome='failed',network_fee=5000,failure_json='{}' WHERE payout_id=1`)
			guard = "sol_return_history_guard"
		}
	}
	if target == 90 {
		if err = m.Migrate(90); err != nil {
			t.Fatal(err)
		}
		// The previous release only registered native collectors.
		const collector = "BCtgf5ehAvGft18x6wdc2DrxFo2ZVYLNYS4XzrNXjsrs"
		mustExec(t, db, "UPDATE merchant_combined_sol_quote SET snapshot_json=JSON_OBJECT('Recipient',?,'AssetID','solana-devnet:usdc') WHERE id=1", collector)
		for _, v := range []uint{91, 90, 91} {
			if err = m.Migrate(v); err != nil {
				t.Fatal(err)
			}
		}
		var count int
		if err = db.QueryRow("SELECT COUNT(*) FROM merchant_combined_sol_collector WHERE owner=?", collector).Scan(&count); err != nil || count != 1 {
			t.Fatal("USDC collector not restored", err, count)
		}
		mustExec(t, db, `UPDATE merchant_combined_sol_return SET eligibility='verified',responsibility='payer',reviewed_by='ops',review_reason='fixture',reviewed_at=UTC_TIMESTAMP(3),
			fee_quote_idx=REPEAT('c',32),usd_per_sol=100,fee_cap_lamports=5000,fee_cap_usd=0,quote_expires_at=UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE,
			funding_cap_lamports=754475,funding_cap_usd=0.07 WHERE id=1`)
		guard = "return_funding_guard"
	}
	if err = m.Migrate(target); err == nil || !strings.Contains(err.Error(), guard) {
		t.Fatal("expected reservation history guard", err)
	}
	var held bool
	if err = db.QueryRow("SELECT balance=0 AND held_balance=3 FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&held); err != nil || !held {
		t.Fatal("downgrade changed reserved funds", err)
	}
}

func TestCombinedBaseETHMigration(t *testing.T) {
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "combined_base_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(91); err != nil {
		t.Fatal(err)
	}
	seedBaseMerchant(t, db)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
		VALUES(1,'base','Shop','Book',10,15,'combined',?,'https://example.test','open',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE)`, strings.Repeat("a", 32))
	for _, version := range []uint{92, 93, 94, 95, 96, 97, 98, 99, 100, 101, 102, 103, 104, 105, 106, 107, 108, 109, 110, 111, 112, 113, 114, 115, 116, 117, 118, 119, 120, 121, 122, 123, 124, 125, 126, 125, 124, 123, 122, 121, 120, 119, 118, 117, 116, 115, 114, 113, 112, 111, 110, 109, 108, 107, 106, 105, 104, 103, 102, 101, 100, 99, 98, 97, 96, 95, 94, 93, 92, 91, 92} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(err)
		}
		var intact bool
		if err = db.QueryRow("SELECT state='open' AND amount_usd=10 AND methods='combined' FROM merchant_order WHERE order_no='base'").Scan(&intact); err != nil || !intact {
			t.Fatal("legacy order lost", err)
		}
	}
	mustExec(t, db, "INSERT INTO user_account(user_id,kind,balance) VALUES(1,'usd_balance',3.00)")
	ledger := account.New(am.NewUserAccountModel(sqlx.NewSqlConnFromDB(db)))
	err = transaction.New(db).TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		hold, e := ledger.Hold(ctx, tx, account.HoldRequest{UserID: 1, BusinessID: 1, BusinessType: account.BusinessCombinedBasePrincipal, Amount: decimal.NewFromInt(3)})
		if e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, `INSERT INTO merchant_combined_base_quote(quote_idx,order_id,payer_id,balance_usd,snapshot_json,state,expires_at,reserved_at,principal_hold_id)
			VALUES(?,1,1,3,'{}','reserved_unsigned',UTC_TIMESTAMP(3)+INTERVAL 30 SECOND,UTC_TIMESTAMP(3),?)`, strings.Repeat("b", 32), hold)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Migrate(91); err == nil || !strings.Contains(err.Error(), "combined_base_rollback_guard") {
		t.Fatal("reserved funds lost on downgrade", err)
	}
}
