package support

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
)

func TestSupportConfigAndSignature(t *testing.T) {
	c := Config{URL: "http://127.0.0.1:8090", ProjectIdx: "wallet", APIKey: strings.Repeat("a", 32), WebhookSecret: strings.Repeat("b", 32)}
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	if err := (Config{}).Check(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.URL = "http://example.com" },
		func(c *Config) { c.ProjectIdx = "" }, func(c *Config) { c.APIKey = "" },
		func(c *Config) { c.WebhookSecret = c.APIKey },
	} {
		invalid := c
		change(&invalid)
		if invalid.Check() == nil {
			t.Fatal("unsafe or incomplete credentials accepted")
		}
	}
	raw := []byte(`{"project_idx":"wallet", "message_idx":3}`)
	mac := hmac.New(sha256.New, []byte(c.WebhookSecret))
	mac.Write(raw)
	header := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !c.Verify(raw, header) || c.Verify(append(raw, ' '), header) || c.Verify(raw, "") || (Config{}).Verify(raw, header) {
		t.Fatal("callback must have a valid signature on the exact request bytes")
	}
}

func TestSupportHistoryErrors(t *testing.T) {
	for _, tc := range []struct {
		status  int
		payload string
		empty   bool
	}{
		{404, `{"error":"not_found"}`, true},
		{404, "<html>wrong endpoint</html>", false},
		{401, `{"error":"unauthorized"}`, false},
		{200, `{"messages":[{"idx":1,"sender":"other","content":"hi","created_at":123}]}`, false},
		{200, `{"messages":null}`, false},
		{200, `{"messages":[],"more":true}`, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.payload)
		}))
		page, err := (Config{URL: server.URL}).History(t.Context(), "01234567890123456", 0)
		server.Close()
		if tc.empty {
			if err != nil || page.Messages == nil || len(page.Messages) > 0 {
				t.Fatalf("first visit: %+v, %v", page, err)
			}
			continue
		}
		var failure *apperror.Error
		if !errors.As(err, &failure) || failure.Code != apperror.ServiceUnavailable {
			t.Fatalf("upstream %d %q: %v", tc.status, tc.payload, err)
		}
	}
}

func TestSupportNoRedirectOrOversizeSend(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/messages" {
			t.Error("forwarded project credentials on redirect")
			return
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	c := Config{URL: server.URL}
	for _, text := range []string{" ", strings.Repeat("字", MaxContent+1), strings.Repeat("🙂", MaxContent)} {
		want := apperror.InvalidArgument
		if strings.HasPrefix(text, "🙂") {
			want = apperror.ServiceUnavailable
		}
		_, err := c.Send(t.Context(), "01234567890123456", "", "req-1", text)
		var failure *apperror.Error
		if !errors.As(err, &failure) || failure.Code != want {
			t.Fatalf("send: %v, want %s", err, want)
		}
	}
}
