//go:build integration

package server

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	shared "github.com/0xabcd-k/DexWallet/backend/svc"
)

func checkSupportBrowser(t *testing.T, s *shared.ServiceContext, ts *httptest.Server, binary, launch, otherToken string) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	echo, err := testRun.StartEcho(ctx, binary, ts.URL+"/v1/support/replies")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := echo.Close(); err != nil {
			t.Error(err)
		}
	}()
	original := s.Config.Support
	defer func() { s.Config.Support = original }()
	s.Config.Support = echo.Config
	runUserBrowser(t, ctx, ts.Config.Handler, "support.mjs", map[string]string{
		"launch": launch, "otherToken": otherToken, "echo": echo.Config.URL, "agent": echo.AgentToken,
	})
}
