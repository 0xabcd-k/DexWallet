// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ApplyTreasuryMoveLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewApplyTreasuryMoveLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ApplyTreasuryMoveLogic {
	return &ApplyTreasuryMoveLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ApplyTreasuryMoveLogic) ApplyTreasuryMove(req *types.ApplyTreasuryMoveRequest) (resp *types.TreasuryMoveResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx
	row, err := s.Backoffice.ApplyTreasuryMove(l.ctx, a.Actor, domain.MoveRequest{RequestKey: req.RequestKey, Purpose: req.Purpose, Sender: req.Sender, Recipient: req.Recipient, AssetID: req.AssetId, Quantity: req.Quantity, Reason: req.Reason}, treasuryAddresses(s.Config, chainassets.SolanaDevnet), s.ChainAssets)
	if err != nil {
		return nil, err
	}
	v, err := moveData(s.Backoffice, a.Actor, row)
	if err != nil {
		return nil, err
	}
	return &types.TreasuryMoveResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: v}, nil
}
