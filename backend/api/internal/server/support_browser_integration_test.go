//go:build integration

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	shared "github.com/0xabcd-k/DexWallet/backend/svc"
)

func checkSupportBrowser(t *testing.T, s *shared.ServiceContext, ts *httptest.Server, binary, launch, otherToken string) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	// Keep the wallet available but reject callbacks until a real Echo restart.
	var accepting atomic.Bool
	callback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !accepting.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		ts.Config.Handler.ServeHTTP(w, r)
	}))
	defer callback.Close()
	echo, err := testRun.StartEcho(ctx, binary, callback.URL+"/v1/support/replies")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := echo.Close(); err != nil {
			t.Error(err)
		}
	}()
	// Only the Node driver can stop this disposable process. These test controls
	// are bound to a separate loopback port and never mounted on the wallet API.
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+echo.AgentToken {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var err error
		switch r.URL.Path {
		case "/stop":
			err = echo.Stop()
		case "/restart":
			accepting.Store(true)
			err = echo.Start(ctx)
		default:
			http.NotFound(w, r)
			return
		}
		if err != nil {
			t.Errorf("Echo %s: %v", r.URL.Path, err)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer control.Close()
	original := s.Config.Support
	defer func() { s.Config.Support = original }()
	s.Config.Support = echo.Config
	runUserBrowser(t, ctx, ts.Config.Handler, "support.mjs", map[string]string{
		"launch": launch, "otherToken": otherToken, "echo": echo.Config.URL, "agent": echo.AgentToken, "control": control.URL,
	})
}
