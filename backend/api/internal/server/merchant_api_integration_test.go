//go:build integration

package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/golang-jwt/jwt/v4"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const integrationPath = "/v1/merchant/integration"
const returnPath = "/v1/merchant/checkout-return"
const shopReturn = "https://shop.example/receipt"
const alternateReturn = "https://shop.example/orders"

func readIntegration(t *testing.T, call orderHTTPCall, token string) types.MerchantIntegrationData {
	t.Helper()
	_, raw := call("GET", integrationPath, token, nil, 200, "OK")
	var v types.MerchantIntegrationData
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func checkMerchantAPI(t *testing.T, s *shared.ServiceContext, admin, merchant, other string, p, otherP types.MerchantOnboardingData, call func(string, string, string, any, int, string) (http.Header, json.RawMessage), api http.Handler) {
	t.Helper()
	ctx := context.Background()
	const manage = "/v1/merchant/api-credential"
	const identity = "/v1/merchant-api/identity"
	read := func(token string) types.MerchantAPICredentialData {
		t.Helper()
		_, b := call("GET", manage, token, nil, 200, "OK")
		var v types.MerchantAPICredentialData
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	newKey := func() (*ecdsa.PrivateKey, string, string) {
		t.Helper()
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(der)
		return k, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), hex.EncodeToString(digest[:])
	}
	empty := read(merchant)
	if empty.State != bo.CredentialNone || empty.Version != 0 || !empty.CanManage || empty.Audience == "" || read(other).CanManage {
		t.Fatal("initial credential state", empty)
	}
	a, pa, fa := newKey()
	b, pb, fb := newKey()
	change := types.ChangeMerchantCredentialRequest{MerchantIdx: p.MerchantIdx, Operation: bo.RegisterKey, PublicKey: pa, Reason: "first registration"}
	call("POST", manage, other, change, 404, "NOT_FOUND")
	foreign := change
	foreign.MerchantIdx = otherP.MerchantIdx
	call("POST", manage, other, foreign, 409, "CONFLICT")
	bad := change
	bad.PublicKey = "not a public key"
	call("POST", manage, merchant, bad, 400, "INVALID_ARGUMENT")
	call("POST", manage, merchant, change, 200, "OK")
	call("POST", manage, merchant, change, 409, "CONFLICT")
	if v := read(merchant); v.Version != 1 || v.State != bo.Active || v.Fingerprint != fa {
		t.Fatal("registered", v)
	}
	id, err := s.Backoffice.Decode(bo.MerchantProfile, p.MerchantIdx)
	if err != nil {
		t.Fatal(err)
	}
	body := types.MerchantIdentityCheckRequest{Challenge: "integration request"}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	claims := func(version int64) jwt.MapClaims {
		t.Helper()
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			t.Fatal(err)
		}
		jti := hex.EncodeToString(nonce[:])
		if err := testRun.Record("redis", fmt.Sprintf("%s:request_nonce:%d:%s", empty.Audience, id, jti)); err != nil {
			t.Fatal(err)
		}
		now := time.Now().Unix()
		return jwt.MapClaims{"iss": p.MerchantIdx, "aud": empty.Audience, "iat": now, "exp": now + 60, "version": version, "jti": jti, "method": "POST", "target": identity, "body_sha256": hex.EncodeToString(digest[:])}
	}
	sign := func(key *ecdsa.PrivateKey, c jwt.MapClaims) string {
		t.Helper()
		signed, err := jwt.NewWithClaims(jwt.SigningMethodES256, c).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return signed
	}
	call("POST", identity, merchant, body, 401, "UNAUTHENTICATED")
	valid := claims(1)
	sig := sign(a, valid)
	call("GET", manage, sig, nil, 401, "UNAUTHENTICATED")
	call("POST", identity, sig, types.MerchantIdentityCheckRequest{Challenge: "different"}, 401, "UNAUTHENTICATED")
	call("POST", identity+"?other=1", sig, body, 401, "UNAUTHENTICATED")
	call("POST", identity, sign(b, valid), body, 401, "UNAUTHENTICATED")
	for _, adjust := range []func(jwt.MapClaims){
		func(c jwt.MapClaims) { c["aud"] = "another_environment" },
		func(c jwt.MapClaims) { c["method"] = "GET" },
		func(c jwt.MapClaims) { c["exp"] = time.Now().Unix() - 1; c["iat"] = time.Now().Unix() - 10 },
		func(c jwt.MapClaims) { c["iat"] = time.Now().Unix() + 120; c["exp"] = time.Now().Unix() + 200 },
		func(c jwt.MapClaims) { c["exp"] = time.Now().Unix() + 600 },
		func(c jwt.MapClaims) { c["iss"] = otherP.MerchantIdx },
	} {
		c := claims(1)
		adjust(c)
		call("POST", identity, sign(a, c), body, 401, "UNAUTHENTICATED")
	}
	h, reply := call("POST", identity, sig, body, 200, "OK")
	var who types.MerchantIdentityCheckData
	if err := json.Unmarshal(reply, &who); err != nil || who.MerchantIdx != p.MerchantIdx || who.CredentialVersion != 1 || who.Challenge != body.Challenge || who.MerchantState != bo.Active || h.Get("X-Access-Token") != "" {
		t.Fatal("wrong principal", who, err)
	}
	call("POST", identity, sig, body, 409, "CONFLICT")

	// A lost replay-store acknowledgement must never grant the request. Use a
	// closed, isolated Redis client rather than interrupting the shared instance.
	closed := redis.NewClient(s.Redis.Options())
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	unavailable, err := bo.New(*s.Config.Backoffice, *s.Config.Auth, sqlx.NewSqlConnFromDB(s.DB), s.Tx, s.Users, s.UserIdx, closed, s.Namespace, s.Config.IDSecret, nil, s.Accounts, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = unavailable.VerifyMerchantRequest(ctx, sign(a, claims(1)), "POST", identity, raw)
	var app *apperror.Error
	if !errors.As(err, &app) || app.Code != apperror.ServiceUnavailable {
		t.Fatal("failed open on unavailable nonce store", err)
	}

	// Approve a second enterprise under distinct registration details and give
	// it a valid key, so isolation is exercised between two live merchants.
	reviewOther := "/v1/admin/merchant-applications/" + otherP.MerchantIdx + "/review"
	call("POST", reviewOther, admin, types.ReviewMerchantApplicationRequest{Revision: otherP.Revision, Decision: bo.Return, Reason: "verify registration"}, 200, "OK")
	otherP.Details.RegistrationNumber = "Other-Reg-02"
	call("POST", "/v1/merchant/onboarding", other, types.SaveMerchantApplicationRequest{EnterpriseIdx: otherP.EnterpriseIdx, Revision: otherP.Revision + 1, Operation: bo.SubmitApplication, Details: otherP.Details}, 200, "OK")
	call("POST", reviewOther, admin, types.ReviewMerchantApplicationRequest{Revision: otherP.Revision + 2, Decision: bo.Approve, Reason: "distinct enterprise verified"}, 200, "OK")
	foreign.PublicKey = pb
	call("POST", manage, other, foreign, 200, "OK")
	own, another := readIntegration(t, call, merchant), readIntegration(t, call, other)
	if own.State != bo.Active || own.DisplayName != p.Details.DisplayName || own.Credential.Fingerprint != fa || own.Credential.MerchantIdx != p.MerchantIdx || another.Credential.MerchantIdx != otherP.MerchantIdx || another.Credential.Fingerprint != fb || !own.BalancePaymentsEnabled {
		t.Fatal("merchant profile or credential mismatch", own, another)
	}
	if len(own.CheckoutReturn.AllowedUrls) != 2 || len(another.CheckoutReturn.AllowedUrls) != 0 {
		t.Fatal("allowlist crossed merchant boundary", own.CheckoutReturn, another.CheckoutReturn)
	}
	dest := types.ChangeMerchantReturnRequest{Operation: bo.ReturnSave, MerchantIdx: p.MerchantIdx, TargetUrl: shopReturn, Reason: "add receipt page"}
	call("POST", returnPath, admin, dest, 401, "UNAUTHENTICATED")
	call("POST", returnPath, other, dest, 404, "NOT_FOUND")
	dest.MerchantIdx = otherP.MerchantIdx
	call("POST", returnPath, other, dest, 400, "INVALID_ARGUMENT")
	otherClaims := claims(1)
	otherClaims["iss"] = otherP.MerchantIdx
	otherID, err := s.Backoffice.Decode(bo.MerchantProfile, otherP.MerchantIdx)
	if err != nil {
		t.Fatal(err)
	}
	if err := testRun.Record("redis", fmt.Sprintf("%s:request_nonce:%d:%s", empty.Audience, otherID, otherClaims["jti"])); err != nil {
		t.Fatal(err)
	}
	call("POST", identity, sign(a, otherClaims), body, 401, "UNAUTHENTICATED")
	_, ownReply := call("POST", identity, sign(b, otherClaims), body, 200, "OK")
	if json.Unmarshal(ownReply, &who) != nil || who.MerchantIdx != otherP.MerchantIdx {
		t.Fatal("foreign merchant exposed", who)
	}
	orderSignature := func(method, path string, body any) string {
		c := claims(1)
		var payload []byte
		if body != nil {
			var err error
			payload, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		hash := sha256.Sum256(payload)
		c["method"] = method
		c["target"] = path
		c["body_sha256"] = hex.EncodeToString(hash[:])
		return sign(a, c)
	}
	checkMerchantOrders(t, s, merchant, other, orderSignature, call)
	t.Run("enterprise Node client", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("Node.js is required for the optional enterprise client example")
		}
		keyFile := filepath.Join(t.TempDir(), "merchant.pem")
		der, err := x509.MarshalPKCS8PrivateKey(a)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Journal the sample's random nonce before the normal HTTP stack verifies it.
			// This wrapper only exists in the isolated test environment.
			var c bo.MerchantRequestClaims
			_, _, err := jwt.NewParser().ParseUnverified(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), &c)
			if err == nil {
				err = testRun.Record("redis", fmt.Sprintf("%s:request_nonce:%d:%s", empty.Audience, id, c.ID))
			}
			if err != nil {
				http.Error(w, "test journal error", 500)
				return
			}
			api.ServeHTTP(w, r)
		}))
		defer server.Close()
		out, err := exec.Command(node, "../../../../frontend/apps/merchant/public/merchant_api_check.mjs", server.URL, p.MerchantIdx, "1", empty.Audience, keyFile).CombinedOutput()
		if err != nil {
			t.Fatalf("sample failed: %v %s", err, out)
		}
		var sample types.MerchantIdentityCheckData
		if json.Unmarshal(out, &sample) != nil || sample.MerchantIdx != p.MerchantIdx || sample.CredentialVersion != 1 {
			t.Fatal("unexpected sample response")
		}
		out, err = exec.Command(node, "../../../../frontend/apps/merchant/public/merchant_api_check.mjs", server.URL, p.MerchantIdx, "1", empty.Audience, keyFile, "shop-001").CombinedOutput()
		var order types.MerchantOrderData
		if err != nil || json.Unmarshal(out, &order) != nil || order.OrderNo != "shop-001" || order.Idx == "" {
			t.Fatalf("sample order lookup: %v %s", err, out)
		}
	})
	staleOrderProof, err := s.Backoffice.VerifyMerchantRequest(ctx, orderSignature("GET", "/v1/merchant-api/orders/shop-001", nil), "GET", "/v1/merchant-api/orders/shop-001", nil)
	if err != nil {
		t.Fatal(err)
	}
	ownOther, err := s.Backoffice.Authenticate(ctx, bo.Merchant, other, "disable second merchant account")
	if err != nil {
		t.Fatal(err)
	}
	otherAccountIdx, err := s.Backoffice.Idx(bo.Merchant, ownOther.Actor.ID)
	if err != nil {
		t.Fatal(err)
	}
	call("POST", "/v1/admin/accounts/status", admin, types.BackofficeStatusRequest{Realm: "merchant", Idx: otherAccountIdx, Status: "disabled", Reason: "disable second merchant"}, 200, "OK")
	call("POST", identity, sign(b, otherClaims), body, 401, "UNAUTHENTICATED")

	change.PublicKey = pb
	change.ExpectedVersion = 1
	auth, err := s.Backoffice.Authenticate(ctx, bo.Merchant, merchant, "rotation")
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := s.Backoffice.ChangeCredential(ctx, auth.Actor, p.MerchantIdx, 1, bo.RegisterKey, pb, "rotation")
			out <- err
		}()
	}
	succeeded, conflict := 0, 0
	for range 2 {
		err := <-out
		if err == nil {
			succeeded++
		} else if errors.As(err, &app) && app.Code == apperror.Conflict {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if got := read(merchant); succeeded != 1 || conflict != 1 || got.Version != 2 || got.Fingerprint != fb {
		t.Fatal("rotation", got, succeeded, conflict)
	}
	call("POST", identity, sign(a, claims(1)), body, 401, "UNAUTHENTICATED")
	call("POST", identity, sign(a, claims(2)), body, 401, "UNAUTHENTICATED")
	if _, err := s.Backoffice.CloseOrder(bo.WithMerchantIdentity(ctx, staleOrderProof), "shop-001"); err == nil {
		t.Fatal("rotated proof closed order")
	}
	second := sign(b, claims(2))
	for range 2 {
		go func() { _, err := s.Backoffice.VerifyMerchantRequest(ctx, second, "POST", identity, raw); out <- err }()
	}
	succeeded, conflict = 0, 0
	for range 2 {
		err := <-out
		if err == nil {
			succeeded++
		} else if errors.As(err, &app) && app.Code == apperror.Conflict {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if succeeded != 1 || conflict != 1 {
		t.Fatal("nonce accepted twice", succeeded, conflict)
	}

	change.ExpectedVersion = 2
	change.PublicKey = pa
	call("POST", manage, merchant, change, 409, "CONFLICT")
	change.Operation = bo.RevokeKey
	change.PublicKey = ""
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit ADD CONSTRAINT test_key_audit CHECK (reason<>'blocked key audit' OR result<>'success')"); err != nil {
		t.Fatal(err)
	}
	change.Reason = "blocked key audit"
	call("POST", manage, merchant, change, 500, "INTERNAL_ERROR")
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit DROP CHECK test_key_audit"); err != nil {
		t.Fatal(err)
	}
	call("POST", identity, sign(b, claims(2)), body, 200, "OK")
	review := "/v1/admin/merchant-applications/" + p.MerchantIdx + "/review"
	call("POST", review, admin, types.ReviewMerchantApplicationRequest{Revision: p.Revision, Decision: bo.Pause, Reason: "pause new orders"}, 200, "OK")
	if v := readDashboard(t, call, merchant); v.State != bo.Paused || v.Reason != "pause new orders" || v.OrderCount == 0 {
		t.Fatal("paused merchant lost history", v)
	}
	if v := readIntegration(t, call, merchant); v.State != bo.Paused || v.BalancePaymentsEnabled || !v.Credential.CanManage || v.Credential.Version != 2 || v.Credential.Fingerprint != fb {
		t.Fatal("paused integration lost rotated credential", v)
	}
	checkPausedMerchant(t, call, admin, merchant, p.MerchantIdx, otherP.MerchantIdx)
	pausedInput := orderFixture("paused-new")
	call("POST", "/v1/merchant/orders", merchant, pausedInput, 403, "PERMISSION_DENIED")
	call("POST", "/v1/merchant/orders", merchant, orderFixture("shop-001"), 200, "OK")
	_, reply = call("POST", identity, sign(b, claims(2)), body, 200, "OK")
	if json.Unmarshal(reply, &who) != nil || who.MerchantState != bo.Paused {
		t.Fatal("paused merchant identity", who)
	}
	call("POST", review, admin, types.ReviewMerchantApplicationRequest{Revision: p.Revision + 1, Decision: bo.Resume, Reason: "restore"}, 200, "OK")
	change.Reason = "remove retired integration"
	call("POST", manage, merchant, change, 200, "OK")
	if v := readIntegration(t, call, merchant); v.Credential.State != bo.CredentialRevoked || v.Credential.Fingerprint != "" || v.Credential.Version != 3 {
		t.Fatal("stale revoked credential", v)
	}
	if v := read(merchant); v.State != bo.CredentialRevoked || v.Version != 3 || v.Fingerprint != "" {
		t.Fatal("revoked", v)
	}
	call("POST", identity, sign(b, claims(2)), body, 401, "UNAUTHENTICATED")
	call("POST", identity, sign(b, claims(3)), body, 401, "UNAUTHENTICATED")
	change.ExpectedVersion = 3
	change.PublicKey = pb
	change.Operation = bo.RegisterKey
	call("POST", manage, merchant, change, 409, "CONFLICT")
	_, audit := call("GET", "/v1/admin/audits", admin, nil, 200, "OK")
	if !strings.Contains(string(audit), "remove retired integration") || strings.Contains(string(audit), "BEGIN PUBLIC KEY") || strings.Contains(string(audit), sig) {
		t.Fatal("audit visibility")
	}
}
