package middleware

import (
	"net/http"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
)

// UserAuth supplies the verified claims. A Mini App or legacy session cannot
// acquire App access by changing the request origin or renewing its token.
func RequireAppChain(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, err := httpapi.Authorized(r.Context())
		if err == nil && !a.CanUseAppChain(r.Context()) {
			err = apperror.New(apperror.PermissionDenied, nil)
		}
		if err != nil {
			httpapi.Error(r.Context(), w, err)
			return
		}
		next(w, r)
	}
}
