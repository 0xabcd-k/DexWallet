//go:build integration

package integration

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func TestAdminDeliveryRetry(t *testing.T) {
	const name = "delivery_retry"
	ctx, db, ledger, disabled, _ := settlementFixture(t, name, false)
	ns := testRun.Name("redis", name)
	admin := reviewAdmin(t, db, disabled, ns)
	merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
	mustExec(t, db, "UPDATE merchant_user SET must_change_password=0 WHERE id=1")
	mustExec(t, db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,3,'https://shop.example/receive')")
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
 VALUES(1,'book','Shop','Book',12.50,15,'balance',REPEAT('a',32),'https://shop.example','paid',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE)`)
	mustExec(t, db, `INSERT INTO merchant_delivery(merchant_id,order_id,order_no,amount_usd,endpoint_version,state,attempts,round_attempts)
 VALUES(1,1,'book',12.50,3,'attention',54,6)`)
	mustExec(t, db, `INSERT INTO merchant_delivery_attempt(delivery_id,attempt,endpoint_version,outcome,finished_at)
 WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n<54)
 SELECT 1,n,3,'timeout',UTC_TIMESTAMP(6) FROM seq`)
	event, err := disabled.Idx(bo.DeliveryRealm, 1)
	if err != nil {
		t.Fatal(err)
	}
	view, err := disabled.AdminDelivery(ctx, admin, event, 2)
	if err != nil || view.RetryStatus != "unavailable" || len(view.History) != 4 || view.History[0].Attempt != 4 || view.History[3].Attempt != 1 {
		t.Fatal("history without signing", err, view.RetryStatus, len(view.History))
	}
	var issue *apperror.Error
	err = disabled.RetryAdminDelivery(ctx, admin, event, 3, 54, "receiver recovered")
	if !errors.As(err, &issue) || issue.Code != apperror.ServiceUnavailable {
		t.Fatal("queued a retry without signing", err)
	}

	// Both operators see the same last attempt. Neither call performs a POST.
	client := redis.NewClient(&redis.Options{Addr: testenv.RedisAddress, Password: os.Getenv("DEXWALLET_REDIS_PASSWORD")})
	t.Cleanup(func() { client.Close() })
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newMerchantFixtureService(sqlx.NewSqlConnFromDB(db), ledger.tx, nil, client, ns, ledger.accounts, bo.Config{WebhookSeed: base64.StdEncoding.EncodeToString(key.Seed())})
	if err != nil {
		t.Fatal(err)
	}
	merchantIdx, err := s.Idx(bo.MerchantProfile, 1)
	if err != nil {
		t.Fatal(err)
	}
	command := bo.WebhookCommand{Operation: bo.WebhookRetry, EventIdx: event, MerchantIdx: merchantIdx, ExpectedVersion: 3, ExpectedAttempts: 54, Reason: "recovered"}
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() { <-start; results <- s.ChangeWebhook(ctx, merchant, command) }()
	go func() { <-start; results <- s.RetryAdminDelivery(ctx, admin, event, 3, 54, "receiver recovered") }()
	close(start)
	var successes int
	for range 2 {
		if err := <-results; err == nil {
			successes++
		} else if !errors.As(err, &issue) || issue.Code != apperror.Conflict {
			t.Fatal(err)
		}
	}
	var rounds, attempts, audits int
	var pending bool
	err = db.QueryRow(`SELECT round_attempts,attempts,state='pending' AND due_at IS NOT NULL,
    (SELECT COUNT(*) FROM backoffice_audit WHERE action IN ('merchant_webhook','retry_delivery') AND result='success')
   FROM merchant_delivery WHERE id=1`).Scan(&rounds, &attempts, &pending, &audits)
	if err != nil || successes != 1 || audits != 1 || !pending || rounds != 0 || attempts != 54 {
		t.Fatal("retry did not start exactly one new round", err, successes, audits, pending, rounds, attempts)
	}
}
