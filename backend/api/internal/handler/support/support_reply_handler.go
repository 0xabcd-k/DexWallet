// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package support

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/logic/support"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
)

func SupportReplyHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Verify Echo's signature over the original bytes before trusting any fields.
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if err != nil {
			httpapi.Error(r.Context(), w, apperror.New(apperror.InvalidArgument, err))
			return
		}
		if !svcCtx.Config.Support.Verify(raw, r.Header.Get("X-Echo-Signature")) {
			httpapi.Error(r.Context(), w, apperror.New(apperror.Unauthenticated, nil))
			return
		}
		var req types.SupportReplyRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			httpapi.Error(r.Context(), w, apperror.New(apperror.InvalidArgument, err))
			return
		}

		l := support.NewSupportReplyLogic(r.Context(), svcCtx)
		err = l.SupportReply(&req)
		if err != nil {
			httpapi.Error(r.Context(), w, err)
		} else {
			w.WriteHeader(http.StatusOK)
		}
	}
}
