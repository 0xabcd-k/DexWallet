// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package support

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/logic/support"
)

type SupportReplyLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSupportReplyLogic(ctx context.Context, s *svc.ServiceContext) *SupportReplyLogic {
	return &SupportReplyLogic{ctx, s}
}
func (l *SupportReplyLogic) SupportReply(req *types.SupportReplyRequest) error {
	if req.ProjectIdx != l.svcCtx.Config.Support.ProjectIdx {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	if req.Event != support.ReplyEvent || req.ConversationIdx <= 0 || req.MessageIdx <= 0 || req.CreatedAt <= 0 || !support.ValidContent(req.Content) {
		return apperror.New(apperror.InvalidArgument, nil)
	}
	id, err := httpapi.DecodeIdx(l.svcCtx.Config.IDSecret, idcodec.User, req.UserIdx)
	if err != nil {
		return err
	}
	return l.svcCtx.SupportReplies.Advance(l.ctx, req.ProjectIdx, id, req.MessageIdx)
}
