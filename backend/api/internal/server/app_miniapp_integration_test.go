//go:build integration

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/auth"
	"github.com/0xabcd-k/DexWallet/backend/session"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
)

func checkAppMiniAppRecovery(t *testing.T, s *shared.ServiceContext, api http.Handler, mail *sessionMail, proofs *auth.Proofs, serial string) {
	const telegramID = 54001
	const email = "cross-client@example.com"
	ctx, cancel := context.WithTimeout(t.Context(), auth.ResendInterval+120*time.Second)
	defer cancel()
	ids, idx := prepareTransferUsers(t, ctx, s, telegramID)
	key := proofs.Key(auth.ProductRealm, email)
	for _, k := range []string{key, key + ":cooldown"} {
		if err := testRun.Record("redis", k); err != nil {
			t.Fatal(err)
		}
	}
	// Only the browser driver reads the local mailbox. The APK and the Mini
	// App use separate, single-use challenges through the normal HTTP routes.
	mailbox := filepath.Join(t.TempDir(), "code")
	mail.mu.Lock()
	mail.deliver = func(address, code string) error {
		if address != email {
			return nil
		}
		return os.WriteFile(mailbox, []byte(code), 0600)
	}
	mail.mu.Unlock()
	defer func() {
		mail.mu.Lock()
		mail.deliver = nil
		mail.mu.Unlock()
	}()

	// The packaged Android client calls /v1 directly. Mini App uses /api/v1.
	// Validate the actual login scope on each write and drop only its receipt.
	var appWrites, miniWrites atomic.Int32
	withoutReceipt := func(client session.Client, writes *atomic.Int32) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/v1/user/transfers" {
				api.ServeHTTP(w, r)
				return
			}
			writes.Add(1)
			claims, id, err := s.Tokens.Parse(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			if err != nil || id != ids[0] || claims.Client != client {
				t.Error("unexpected transfer sender or client scope")
			}
			result := httptest.NewRecorder()
			api.ServeHTTP(result, r)
			if result.Code != http.StatusOK {
				t.Errorf("transfer HTTP status %d before response loss", result.Code)
			}
			panic(http.ErrAbortHandler)
		})
	}
	mux := http.NewServeMux()
	mux.Handle("/v1/", withoutReceipt(session.TestAppClient, &appWrites))
	mux.Handle("/", userBrowserHandler(withoutReceipt(session.CentralClient, &miniWrites)))
	site := httptest.NewServer(mux)
	defer site.Close()
	// Prevent a reused HTTP/1 connection from transparently redelivering a POST.
	site.Config.SetKeepAlivesEnabled(false)
	runBrowserDriver(t, ctx, site.URL, "app-miniapp.mjs", map[string]string{
		"serial": serial, "launch": signedMiniAppLaunch(t, proofs, telegramID, 1),
		"email": email, "mailbox": mailbox, "resendMs": strconv.FormatInt(auth.ResendInterval.Milliseconds(), 10),
		"sender": idx[0], "recipientA": idx[1], "recipientB": idx[2],
	})
	if appWrites.Load() != 1 || miniWrites.Load() != 1 {
		t.Fatalf("transfer submissions: app=%d mini=%d", appWrites.Load(), miniWrites.Load())
	}
	checkRecoveredTransfers(t, s, ids)
}
