// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package middleware

import (
	"net"
	"net/http"
	"slices"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/zeromicro/go-zero/core/service"
)

type AuthTransportMiddleware struct {
	svc            *svc.ServiceContext
	testAppEnabled bool
}

func NewAuthTransportMiddleware(s *svc.ServiceContext) *AuthTransportMiddleware {
	c := s.Config
	// Only the isolated test deployment grants App access from the WebView origin.
	enabled := (c.Environment == "local" || c.Environment == "dev") && c.Mode == service.DevMode && slices.Contains(c.CORSOrigins, httpapi.TestAppOrigin)
	return &AuthTransportMiddleware{svc: s, testAppEnabled: enabled}
}
func (m *AuthTransportMiddleware) Handle(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if m.svc.Auth == nil || m.svc.Tokens == nil {
			httpapi.Error(r.Context(), w, apperror.New(apperror.ServiceUnavailable, nil))
			return
		}
		// No trusted-proxy configuration exists yet. Never use client-supplied
		// X-Forwarded-For/X-Real-IP to bypass source rate limits.
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			httpapi.Error(r.Context(), w, apperror.New(apperror.InvalidArgument, err))
			return
		}
		ctx := httpapi.WithSource(r.Context(), host)
		if origins := r.Header.Values("Origin"); m.testAppEnabled && len(origins) == 1 && origins[0] == httpapi.TestAppOrigin {
			ctx = httpapi.WithTestAppOrigin(ctx)
		}
		next(w, r.WithContext(ctx))
	}
}
