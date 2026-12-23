//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	userlogic "github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/user"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func TestTransactionRestrictionConcurrency(t *testing.T) {
	ctx := context.Background()
	f := newLedger(t, "restriction_race")
	if _, err := f.post(funding(1, 1, "25")); err != nil {
		t.Fatal(err)
	}
	conn := sqlx.NewSqlConnFromDB(f.db)
	users := userlogic.New(model.NewUserModel(conn), model.NewEmailIdentityModel(conn), model.NewTelegramIdentityModel(conn), f.tx)
	change := func(id int64, operation string, revision int64) error {
		return f.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
			_, err := users.ChangeRestrictionInSession(ctx, tx, id, "transfer", operation, revision)
			return err
		})
	}
	payments := transferService(f, f.tx)
	sender := transferActor(1)
	first := transferRequest("restricted_sender_01", 2, "1.25")
	// A restriction on the recipient's own transfers does not prevent receipt.
	if err := change(2, userlogic.Restrict, 0); err != nil {
		t.Fatal(err)
	}
	original, err := payments.Submit(ctx, sender, first)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	done := make(chan error, 2)
	for range cap(done) {
		go func() { <-start; done <- change(1, userlogic.Restrict, 0) }()
	}
	close(start)
	var committed, conflicted int
	for range cap(done) {
		err := <-done
		var failure *apperror.Error
		switch {
		case err == nil:
			committed++
		case errors.As(err, &failure) && failure.Code == apperror.Conflict:
			conflicted++
		default:
			t.Fatal(err)
		}
	}
	if committed != 1 || conflicted != 1 {
		t.Fatal("concurrent updates", committed, conflicted)
	}
	replay, err := payments.Submit(ctx, sender, first)
	if err != nil || replay.Id != original.Id {
		t.Fatal("receipt lost", err, replay)
	}
	next := transferRequest("restricted_sender_02", 2, "1.25")
	_, err = payments.Submit(ctx, sender, next)
	var rejection *apperror.Error
	if !errors.As(err, &rejection) || rejection.Code != apperror.TransactionRestricted {
		t.Fatal("new transfer", err)
	}
	assertTransferCount(t, f, 1)
	if err = change(1, userlogic.Restore, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = payments.Submit(ctx, sender, next); err != nil {
		t.Fatal(err)
	}
	assertTransferCount(t, f, 2)
}

func TestTransactionRestrictionMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "restriction_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	const previous = 128
	const current = 129
	if err = m.Migrate(previous); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO user(id,payment_restricted_until) VALUES(1,UTC_TIMESTAMP()+INTERVAL 1 DAY)")
	for _, version := range []uint{current, previous, current} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(version, err)
		}
	}
	var intact bool
	if err = db.QueryRow("SELECT transaction_restrictions=0 AND restriction_revision=0 AND payment_restricted_until>UTC_TIMESTAMP() FROM user WHERE id=1").Scan(&intact); err != nil || !intact {
		t.Fatal("upgrade changed eligibility", err)
	}
	mustExec(t, db, "UPDATE user SET transaction_restrictions=?,restriction_revision=1 WHERE id=1", userlogic.PersonalTransfer)
	if err = m.Migrate(previous); err == nil {
		t.Fatal("downgrade erased an active block")
	}
	if err = db.QueryRow("SELECT transaction_restrictions=? AND restriction_revision=1 FROM user WHERE id=1", userlogic.PersonalTransfer).Scan(&intact); err != nil || !intact {
		t.Fatal("restriction lost", err)
	}
}
