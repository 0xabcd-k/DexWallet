package backoffice

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
)

func hookConfig(t *testing.T, target string) Config {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return Config{WebhookSeed: base64.StdEncoding.EncodeToString(key.Seed()), WebhookTestURL: target}
}

func TestWebhookDestinations(t *testing.T) {
	cfg := hookConfig(t, "http://127.0.0.1:8181/receive")
	if _, err := newWebhookSender(cfg, "test", false); err == nil {
		t.Fatal("non-local test override")
	}
	w, err := newWebhookSender(cfg, "test", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"http://127.0.0.1:8181/other", "https://127.0.0.1/pay", "https://[::1]/", "https://localhost", "http://shop.example/pay", "https://user@shop.example/pay", "https://shop.example:8888/pay", "https://shop.example/pay?secret=value", "https://shop.example/pay#data", "https://shop.example/\nX-Injected:value"} {
		if w.validEndpoint(input) {
			t.Errorf("accepted %q", input)
		}
	}
	if !w.validEndpoint("https://pay.shop.example/receive") || !w.validEndpoint(cfg.WebhookTestURL) {
		t.Fatal("allowed target rejected")
	}
	for _, addr := range []string{"0.0.0.0", "0.10.0.1", "240.0.0.1", "127.0.0.1", "10.1.2.3", "172.17.2.1", "192.168.0.2", "169.254.169.254", "100.64.0.1", "::1", "::ffff:127.0.0.1", "fc00::1", "fe80::1", "64:ff9b::7f00:1", "2002:7f00:1::", "2001:db8::1", "203.0.113.1"} {
		if publicReceiver(netip.MustParseAddr(addr)) {
			t.Errorf("non-public IP %s", addr)
		}
	}
	for _, addr := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		if !publicReceiver(netip.MustParseAddr(addr)) {
			t.Errorf("public IP %s rejected", addr)
		}
	}
}

func TestWebhookRequiresDirectBoundedAcknowledgment(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			http.Redirect(w, r, "/redirected", http.StatusTemporaryRedirect)
		case 2:
			fmt.Fprint(w, `{"eventIdx":"another"}`)
		case 3:
			fmt.Fprint(w, `{"eventIdx":"event"}`, strings.Repeat(" ", 4096))
		default:
			fmt.Fprint(w, `{"eventIdx":"event"}`)
		}
	}))
	defer server.Close()
	w, err := newWebhookSender(hookConfig(t, server.URL), "test", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{outcomeHTTP, outcomeAck, outcomeAck, outcomeAccepted} {
		got, _, err := w.deliver(context.Background(), server.URL, WebhookMessage{EventIdx: "event"})
		if err != nil || got != want {
			t.Fatal(want, got, err)
		}
	}
}
