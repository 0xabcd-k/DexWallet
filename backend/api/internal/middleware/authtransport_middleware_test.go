package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/config"
	"github.com/0xabcd-k/DexWallet/backend/logic/auth"
	"github.com/0xabcd-k/DexWallet/backend/session"
)

func TestAppOriginOnlyEnabledForExplicitLocalDevelopment(t *testing.T) {
	origin := httpapi.TestAppOrigin
	for _, tc := range []struct {
		name, env, mode string
		allow, origins  []string
		want            session.Client
	}{
		{"enabled", "local", "dev", []string{origin}, []string{origin}, session.TestAppClient},
		{"missing allowlist", "local", "dev", nil, []string{origin}, session.CentralClient},
		{"production environment", "production", "dev", []string{origin}, []string{origin}, session.CentralClient},
		{"production mode", "local", "pro", []string{origin}, []string{origin}, session.CentralClient},
		{"missing origin", "local", "dev", []string{origin}, nil, session.CentralClient},
		{"multiple origins", "local", "dev", []string{origin}, []string{origin, origin}, session.CentralClient},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := config.Config{Environment: tc.env, CORSOrigins: tc.allow}
			c.Mode = tc.mode
			m := NewAuthTransportMiddleware(&svc.ServiceContext{Config: c, Auth: &auth.Service{}, Tokens: &session.Tokens{}})
			req := httptest.NewRequest("POST", "/", nil)
			req.Header["Origin"] = tc.origins
			called := false
			m.Handle(func(w http.ResponseWriter, r *http.Request) {
				called = true
				if got := httpapi.RequestClient(r.Context()); got != tc.want {
					t.Fatalf("client = %q, want %q", got, tc.want)
				}
			})(httptest.NewRecorder(), req)
			if !called {
				t.Fatal("request did not reach authentication")
			}
		})
	}
}
