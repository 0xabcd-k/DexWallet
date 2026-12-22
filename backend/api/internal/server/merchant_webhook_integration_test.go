//go:build integration

package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
)

const hookPath = "/v1/merchant/webhook"

type signedWebhook struct {
	data       []byte
	stamp, sig string
}

type webhookSink struct {
	url, publicKey string
	status         atomic.Int32
	received       chan signedWebhook
	blocked        chan struct{}
	release        chan struct{}
}

func newWebhookSink(t *testing.T, c *bo.Config) *webhookSink {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	p := &webhookSink{publicKey: base64.StdEncoding.EncodeToString(der), received: make(chan signedWebhook, 20), blocked: make(chan struct{}, 1), release: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		stamp := r.Header.Get("DexWallet-Timestamp")
		at, e := strconv.ParseInt(stamp, 10, 64)
		sig, decode := base64.StdEncoding.DecodeString(r.Header.Get("DexWallet-Signature"))
		if r.Method != "POST" || r.URL.Path != "/receive" || err != nil || e != nil || decode != nil || time.Since(time.Unix(at, 0)).Abs() > time.Minute || !ed25519.Verify(pub, append([]byte(stamp+"\n"), data...), sig) {
			t.Error("invalid callback signature or request")
			w.WriteHeader(401)
			return
		}
		var msg bo.WebhookMessage
		if json.Unmarshal(data, &msg) != nil || msg.EventIdx == "" {
			t.Error("missing event identity")
			w.WriteHeader(400)
			return
		}
		p.received <- signedWebhook{data, stamp, r.Header.Get("DexWallet-Signature")}
		switch p.status.Load() {
		case 503:
			w.WriteHeader(503)
			return
		case 204:
			w.WriteHeader(204)
			return
		case 409:
			p.blocked <- struct{}{}
			select {
			case <-p.release:
			case <-r.Context().Done():
				return
			}
			w.WriteHeader(409)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"eventIdx": msg.EventIdx})
	}))
	t.Cleanup(server.Close)
	p.url = server.URL + "/receive"
	c.WebhookTestURL = p.url
	c.WebhookSeed = base64.StdEncoding.EncodeToString(key.Seed())
	return p
}

func webhookData(t *testing.T, data []byte) types.MerchantWebhookData {
	t.Helper()
	var v types.MerchantWebhookData
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func hookStep(t *testing.T, s *shared.ServiceContext, want bool) {
	t.Helper()
	if worked, err := s.Backoffice.DeliverWebhook(context.Background()); err != nil || worked != want {
		t.Fatal("dispatch", worked, err)
	}
}

func (p *webhookSink) setup(t *testing.T, s *shared.ServiceContext, token, merchant string, call orderHTTPCall) types.MerchantWebhookData {
	t.Helper()
	_, data := call("GET", hookPath, token, nil, 200, "OK")
	v := webhookData(t, data)
	if !v.Available || v.Version != 0 || v.MerchantIdx != merchant || v.PublicKey != p.publicKey || v.Audience == "" {
		t.Fatal("initial webhook settings", v)
	}
	cmd := types.MerchantWebhookCommand{Operation: bo.WebhookSave, MerchantIdx: merchant, Reason: "enable merchant test receiver", Endpoint: p.url + "/other"}
	call("POST", hookPath, token, cmd, 400, "INVALID_ARGUMENT")
	cmd.Endpoint = p.url
	call("POST", hookPath, token, cmd, 200, "OK")
	call("POST", hookPath, token, cmd, 409, "CONFLICT")
	cmd.Operation, cmd.Endpoint, cmd.ExpectedVersion = bo.WebhookSendTest, "", 1
	_, data = call("POST", hookPath, token, cmd, 200, "OK")
	v = webhookData(t, data)
	if len(v.Items) != 1 || v.Items[0].OrderNo != "" {
		t.Fatal("test event", v)
	}
	if w := readIntegration(t, call, token).Webhook; !w.Available || w.TestState != bo.DeliveryPending || w.Version != 1 || w.TestCreatedAt <= 0 || w.Endpoint != p.url || w.PublicKey != p.publicKey || w.Audience != v.Audience {
		t.Fatal("pending callback test", w)
	}
	hookStep(t, s, true)
	if w := readIntegration(t, call, token).Webhook; w.TestState != bo.DeliveryDone {
		t.Fatal("test acknowledgement", w)
	}
	select {
	case raw := <-p.received:
		var msg bo.WebhookMessage
		if json.Unmarshal(raw.data, &msg) != nil || msg.Type != bo.WebhookTest || msg.Audience != v.Audience || msg.MerchantIdx != merchant || msg.EventIdx != v.Items[0].EventIdx || msg.OrderIdx != "" || msg.PaymentIdx != "" || msg.Amount != "" {
			t.Fatal("test callback had payment fields", msg)
		}
	default:
		t.Fatal("missing test callback")
	}
	hookStep(t, s, false)
	return v
}

const adminDeliveryPath = "/v1/admin/deliveries/"

func readAdminDelivery(t *testing.T, call orderHTTPCall, admin, event string) types.AdminDeliveryData {
	t.Helper()
	_, raw := call("GET", adminDeliveryPath+event, admin, nil, 200, "OK")
	var row types.AdminDeliveryData
	if err := json.Unmarshal(raw, &row); err != nil || row.EventIdx != event || bytes.Contains(raw, []byte("http://")) || bytes.Contains(raw, []byte("signature")) {
		t.Fatal("unexpected admin delivery", err, row.EventIdx)
	}
	return row
}

func (p *webhookSink) checkPayment(t *testing.T, s *shared.ServiceContext, token, admin string, v types.MerchantWebhookData, paid types.MerchantOrderData, call orderHTTPCall) {
	t.Helper()
	current := func() types.MerchantDeliveryData {
		t.Helper()
		_, raw := call("GET", hookPath+"?orderNo="+paid.OrderNo, token, nil, 200, "OK")
		rows := webhookData(t, raw).Items
		if len(rows) != 1 {
			t.Fatal("expected one delivery after payment replay", rows)
		}
		return rows[0]
	}
	due := func() {
		t.Helper()
		res, err := s.DB.Exec("UPDATE merchant_delivery SET due_at=UTC_TIMESTAMP(6)-INTERVAL 1 SECOND WHERE order_no=? AND due_at IS NOT NULL", paid.OrderNo)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Fatal("missing due delivery")
		}
	}
	first := current()
	if first.State != bo.DeliveryPending || first.Attempts != 0 || len(p.received) != 0 {
		t.Fatal(first)
	}
	p.status.Store(204)
	hookStep(t, s, true)
	row := current()
	if row.State != bo.DeliveryPending || row.DueAt <= first.DueAt || row.LastOutcome != "bad_ack" {
		t.Fatal(row)
	}
	hookStep(t, s, false)
	p.status.Store(503)
	for range 5 {
		due()
		hookStep(t, s, true)
	}
	row = current()
	if w := readIntegration(t, call, token).Webhook; w.TestState != bo.DeliveryDone {
		t.Fatal("payment failure overwrote test result", w)
	}
	if row.Attempts != 6 || row.State != bo.DeliveryAttention || row.HttpStatus != 503 || row.DueAt != 0 {
		t.Fatal("retry budget", row)
	}
	work := readWorkbench(t, call, admin, "?scope=delivery")
	if work.Delivery != 1 || len(work.Items) != 1 || work.Items[0].Idx != row.EventIdx || work.Items[0].Attempts != 6 || work.Items[0].HttpStatus != 503 || work.Items[0].OrderNo != paid.OrderNo || work.Items[0].Reason != row.LastOutcome {
		t.Fatal("incorrect delivery attention", work)
	}
	_, raw := call("GET", "/v1/merchant/orders/"+paid.OrderNo, token, nil, 200, "OK")
	var original types.MerchantOrderData
	if json.Unmarshal(raw, &original) != nil || original.State != bo.OrderPaid || original.PaymentIdx != paid.PaymentIdx {
		t.Fatal("notification failure changed payment", original)
	}
	retry := types.MerchantWebhookCommand{MerchantIdx: v.MerchantIdx, ExpectedVersion: v.Version, ExpectedAttempts: row.Attempts, EventIdx: row.EventIdx, Operation: bo.WebhookRetry, Reason: "receiver recovered"}
	path := adminDeliveryPath + row.EventIdx
	call("GET", path, token, nil, 401, "UNAUTHENTICATED")
	call("GET", path+"?page=0", admin, nil, 400, "INVALID_ARGUMENT")
	call("GET", adminDeliveryPath+v.Items[0].EventIdx, admin, nil, 404, "NOT_FOUND")
	detail := readAdminDelivery(t, call, admin, row.EventIdx)
	if detail.EventType != bo.WebhookPaid || detail.OrderIdx != paid.Idx || detail.PaymentIdx != paid.PaymentIdx || detail.AmountUsd != paid.AmountUsd ||
		detail.MerchantIdx != v.MerchantIdx || detail.EndpointVersion != v.Version || detail.CurrentVersion != v.Version || detail.RetryStatus != "ready" ||
		len(detail.History) != 6 || detail.History[0].Attempt != 6 || detail.History[0].HttpStatus != 503 || detail.History[5].Outcome != "bad_ack" {
		t.Fatal("payment delivery evidence", detail)
	}
	adminRetry := types.RetryAdminDeliveryRequest{ExpectedAttempts: row.Attempts, ExpectedVersion: v.Version, Reason: " receiver recovered "}
	call("POST", path+"/retry", token, adminRetry, 401, "UNAUTHENTICATED")
	call("POST", adminDeliveryPath+v.Items[0].EventIdx+"/retry", admin, adminRetry, 404, "NOT_FOUND")
	stale := adminRetry
	stale.ExpectedVersion++
	call("POST", path+"/retry", admin, stale, 409, "CONFLICT")
	stale = adminRetry
	stale.ExpectedAttempts--
	call("POST", path+"/retry", admin, stale, 409, "CONFLICT")
	stale = adminRetry
	stale.Reason = "  "
	call("POST", path+"/retry", admin, stale, 400, "INVALID_ARGUMENT")
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit ADD CONSTRAINT test_delivery_audit CHECK (action<>'retry_delivery' OR result<>'success')"); err != nil {
		t.Fatal(err)
	}
	call("POST", path+"/retry", admin, adminRetry, 500, "INTERNAL_ERROR")
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit DROP CHECK test_delivery_audit"); err != nil {
		t.Fatal(err)
	}
	if current().State != bo.DeliveryAttention {
		t.Fatal("retry survived failed audit")
	}
	_, data := call("POST", path+"/retry", admin, adminRetry, 200, "OK")
	var result types.RetryAdminDeliveryData
	if json.Unmarshal(data, &result) != nil || result.EventIdx != row.EventIdx {
		t.Fatal("wrong event queued", result)
	}
	call("POST", path+"/retry", admin, adminRetry, 409, "CONFLICT")
	call("POST", hookPath, token, retry, 409, "CONFLICT")
	detail = readAdminDelivery(t, call, admin, row.EventIdx)
	if detail.State != bo.DeliveryPending || detail.DueAt == 0 || detail.RetryStatus != "inactive" || detail.Attempts != 6 || len(p.received) != 6 {
		t.Fatal("manual intervention must only queue the event", detail)
	}
	var audits int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM backoffice_audit a JOIN merchant_delivery d ON d.id=a.target_id
  WHERE a.actor_realm='admin' AND a.target_realm='delivery' AND a.action='retry_delivery' AND a.result='success'
    AND a.reason='receiver recovered' AND d.order_no=? AND d.event_version=1`, paid.OrderNo).Scan(&audits); err != nil || audits != 1 {
		t.Fatal("retry audit", audits, err)
	}
	if work = readWorkbench(t, call, admin, "?scope=delivery"); work.Delivery != 0 || len(work.Items) != 0 {
		t.Fatal("redelivery remained in attention queue", work)
	}
	// Simulate losing the worker after the POST. A late negative response must not overwrite the new acknowledgment.
	p.status.Store(409)
	done := make(chan error, 1)
	go func() { _, err := s.Backoffice.DeliverWebhook(context.Background()); done <- err }()
	select {
	case <-p.blocked:
	case <-time.After(4 * time.Second):
		t.Fatal("request was not sent")
	}
	hookStep(t, s, false)
	due()
	p.status.Store(200)
	hookStep(t, s, true)
	close(p.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	hookStep(t, s, false)
	row = current()
	if row.State != bo.DeliveryDone || row.EventIdx != first.EventIdx || row.Attempts != 8 || row.LastOutcome != "accepted" || len(p.received) != 8 {
		t.Fatal(row, len(p.received))
	}
	detail = readAdminDelivery(t, call, admin, row.EventIdx)
	if detail.State != bo.DeliveryDone || detail.RetryStatus != "inactive" || len(detail.History) != 8 || detail.History[1].Outcome != "unknown" {
		t.Fatal("delivered event", detail)
	}
	adminRetry.ExpectedAttempts = row.Attempts
	call("POST", path+"/retry", admin, adminRetry, 409, "CONFLICT")
	var initial []byte
	for range 8 {
		req := <-p.received
		data := req.data
		if initial == nil {
			initial = data
			t.Run("enterprise Node verifies platform signature", func(t *testing.T) {
				node, err := exec.LookPath("node")
				if err != nil {
					t.Skip("Node.js is required for the optional verification example")
				}
				cmd := exec.Command(node, "--input-type=module", "-e", `
                    import { verifyWebhook } from "../../../../frontend/apps/merchant/public/merchant_webhook.mjs";
                    import { readFileSync } from "node:fs";
                    const [stamp, sig, publicKey, merchantIdx, audience] = process.argv.slice(1);
                    const msg = verifyWebhook(readFileSync(0), { "dexwallet-timestamp": stamp, "dexwallet-signature": sig }, { publicKey, merchantIdx, audience });
                    process.stdout.write(msg.eventIdx);`, req.stamp, req.sig, v.PublicKey, v.MerchantIdx, v.Audience)
				cmd.Stdin = bytes.NewReader(data)
				out, err := cmd.CombinedOutput()
				if err != nil || string(out) != first.EventIdx {
					t.Fatalf("merchant verification failed: %v %s", err, out)
				}
			})
		}
		if !bytes.Equal(data, initial) {
			t.Fatal("event changed on replay")
		}
	}
	var msg bo.WebhookMessage
	if json.Unmarshal(initial, &msg) != nil || msg.EventIdx != first.EventIdx || msg.MerchantIdx != v.MerchantIdx || msg.Version != 1 || msg.Type != bo.WebhookPaid || msg.OrderIdx != paid.Idx || msg.OrderNo != paid.OrderNo || msg.PaymentIdx != paid.PaymentIdx || msg.Amount != paid.AmountUsd || msg.Unit != "USD" || msg.Audience != v.Audience {
		t.Fatal("different payment", msg)
	}
	_, raw = call("GET", hookPath+"/attempts?eventIdx="+first.EventIdx, token, nil, 200, "OK")
	var attempts types.MerchantAttemptsData
	if json.Unmarshal(raw, &attempts) != nil || len(attempts.Items) != 8 || attempts.Items[1].Outcome != "unknown" || attempts.Items[0].HttpStatus != 200 {
		t.Fatal("attempt history", string(raw))
	}
	cmd := types.MerchantWebhookCommand{MerchantIdx: v.MerchantIdx, ExpectedVersion: v.Version, Operation: bo.WebhookSendTest, Reason: "verify endpoint change"}
	call("POST", hookPath, token, cmd, 200, "OK")
	cmd.Operation = bo.WebhookDisable
	call("POST", hookPath, token, cmd, 200, "OK")
	hookStep(t, s, true)
	_, raw = call("GET", hookPath, token, nil, 200, "OK")
	if row := webhookData(t, raw).Items[0]; row.State != bo.DeliveryAttention || row.LastOutcome != "endpoint_changed" {
		t.Fatal(fmt.Sprintf("disabled destination %+v", row))
	}
}
