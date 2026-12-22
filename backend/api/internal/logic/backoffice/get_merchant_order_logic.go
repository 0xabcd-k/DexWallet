// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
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
	history, err := s.MerchantOrderHistory(l.ctx, req.OrderNo)
	row := history.Order
	resp, err = httpapi.OrderReply(l.ctx, s, row, err)
	if err != nil {
		return nil, err
	}
	for _, event := range history.Events {
		resp.Data.Timeline = append(resp.Data.Timeline, types.MerchantOrderEvent{Kind: event.Kind, At: event.At.UnixMilli(), EventVersion: event.EventVersion, Attempt: event.Attempt, Outcome: event.Outcome})
	}
	if !history.PostedAt.IsZero() {
		resp.Data.PostedAt = history.PostedAt.UnixMilli()
		resp.Data.PaidBalanceUsd = history.PaidBalance.StringFixed(2)
		resp.Data.PaidChainUsd = history.PaidChain.StringFixed(2)
	}
	if row.TonQuoteIdx.Valid {
		switch resp.Data.RefundState {
		case domain.TONRefundApproved, domain.TONRefundRetryReady, domain.TONRefundExhausted:
			if resp.Data.RefundTonUsdt != "" {
				resp.Data.RefundEnabled = s.RefundsEnabled() && l.svcCtx.ChainAssets.SupportsMerchantTONUSDTPreview()
			} else {
				resp.Data.RefundEnabled = s.RefundsEnabled() && l.svcCtx.ChainAssets.SupportsMerchantTONPreview()
			}
			return resp, nil
		case "", domain.RefundRejected:
		default:
			return resp, nil
		}
		asset, err := s.MerchantTONRefundAsset(l.ctx, l.svcCtx.ChainAssets, row)
		resp.Data.TonRefundPreviewAvailable = asset == chainassets.TONTestnetNative
		resp.Data.TonUsdtRefundPreviewAvailable = asset == chainassets.TONDepositTestUSDT
		return resp, err
	}
	if row.BaseQuoteIdx.Valid {
		switch resp.Data.RefundState {
		case domain.BaseRefundExhausted, domain.BaseRefundRetryReady:
			asset := chainassets.BaseSepoliaETH
			if resp.Data.RefundUsdc != "" {
				asset = baseusdc.AssetID
			}
			resp.Data.RefundEnabled = s.RefundsEnabled() && l.svcCtx.ChainAssets.SupportsMerchantBase(asset)
		case "", domain.RefundRejected:
			asset, err := s.MerchantBaseRefundAsset(l.ctx, l.svcCtx.ChainAssets, row)
			if err != nil {
				return nil, err
			}
			resp.Data.BaseEthRefundPreviewAvailable = asset == chainassets.BaseSepoliaETH
			resp.Data.BaseUsdcRefundPreviewAvailable = asset == baseusdc.AssetID
		}
		return resp, nil
	}
	if resp.Data.RefundState == domain.SolRefundExhausted || resp.Data.RefundState == domain.SolRefundRetryReady {
		asset := chainassets.SolanaDevnetSOL
		if resp.Data.RefundUsdc != "" {
			asset = chainassets.SolanaDevnetUSDC
		} else if resp.Data.RefundTestUsdt != "" {
			asset = resp.Data.TestUsdtRefundAssetId
		}
		resp.Data.RefundEnabled = s.RefundsEnabled() && l.svcCtx.ChainAssets.SupportsMerchantSol(asset)
	}
	if resp.Data.RefundState != "" && resp.Data.RefundState != domain.RefundRejected {
		return resp, nil
	}
	asset, err := s.MerchantSolanaRefundAsset(l.ctx, l.svcCtx.ChainAssets, row)
	if err != nil {
		return nil, err
	}
	resp.Data.SolRefundPreviewAvailable = asset == chainassets.SolanaDevnetSOL
	resp.Data.UsdcRefundPreviewAvailable = asset == chainassets.SolanaDevnetUSDC
	if asset != "" && asset == l.svcCtx.ChainAssets.MerchantTestUSDTAssetID() {
		resp.Data.TestUsdtRefundAssetId = asset
	}
	return resp, nil
}
