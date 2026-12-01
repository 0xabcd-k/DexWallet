package middleware

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/session"
)

type MerchantRequestAuthMiddleware struct{ svc *svc.ServiceContext }

func NewMerchantRequestAuthMiddleware(s *svc.ServiceContext) *MerchantRequestAuthMiddleware {
	return &MerchantRequestAuthMiddleware{svc: s}
}

func (m *MerchantRequestAuthMiddleware) Handle(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if m.svc.Backoffice == nil {
			httpapi.Error(r.Context(), w, apperror.New(apperror.ServiceUnavailable, nil))
			return
		}
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 {
			httpapi.Error(r.Context(), w, session.ErrInvalid)
			return
		}
		parts := strings.Fields(auth[0])
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			httpapi.Error(r.Context(), w, session.ErrInvalid)
			return
		}
		// The outer runtime bounds the request. Pass the exact verified bytes on to goctl's JSON parser.
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" || r.Header.Get("Content-Encoding") != "" {
			httpapi.Error(r.Context(), w, apperror.New(apperror.InvalidArgument, nil))
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			httpapi.Error(r.Context(), w, err)
			return
		}
		id, err := m.svc.Backoffice.VerifyMerchantRequest(r.Context(), parts[1], r.Method, r.URL.RequestURI(), body)
		if err != nil {
			httpapi.Error(r.Context(), w, err)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next(w, r.WithContext(backoffice.WithMerchantIdentity(r.Context(), id)))
	}
}
