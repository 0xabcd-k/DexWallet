// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetMerchantOrderLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetMerchantOrderLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetMerchantOrderLogic {
	return &GetMerchantOrderLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *GetMerchantOrderLogic) GetMerchantOrder(req *types.MerchantOrderNumberRequest) (resp *types.MerchantOrderResponse, err error) {
	s := l.svcCtx.Backoffice
	row, err := s.FindOrder(l.ctx, req.OrderNo)
	resp, err = httpapi.OrderReply(l.ctx, s, row, err)
	if err != nil {
		return nil, err
	}
	if resp.Data.RefundState == domain.SolRefundExhausted || resp.Data.RefundState == domain.SolRefundRetryReady {
		resp.Data.RefundEnabled = s.RefundsEnabled() && l.svcCtx.ChainAssets.SupportsMerchantSol(chainassets.SolanaDevnetSOL)
	}
	if resp.Data.RefundState != "" && resp.Data.RefundState != domain.RefundRejected {
		return resp, nil
	}
	resp.Data.SolRefundPreviewAvailable, err = s.CanPreviewMerchantSolRefund(l.ctx, l.svcCtx.ChainAssets, row)
	if err != nil {
		return nil, err
	}
	return resp, nil
}
