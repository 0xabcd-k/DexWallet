// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type AdminTreasuryLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminTreasuryLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminTreasuryLogic {
	return &AdminTreasuryLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AdminTreasuryLogic) AdminTreasury(req *types.AdminTreasuryRequest) (resp *types.AdminTreasuryResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx
	report, err := s.Backoffice.AdminTreasury(l.ctx, a.Actor, req.Network, req.Page, s.Config.TreasuryAddresses(req.Network), s.ChainAssets)
	if err != nil {
		return nil, err
	}
	data := types.AdminTreasuryData{AsOf: report.AsOf.UnixMilli(), Network: report.Network, EndpointConfigured: report.EndpointConfigured,
		RegisteredCount: report.RegisteredCount, HasMore: report.HasMore, Assets: make([]types.TreasuryAsset, 0, len(report.Assets)), Wallets: make([]types.TreasuryWallet, 0, len(report.Wallets))}
	for _, a := range report.Assets {
		data.Assets = append(data.Assets, types.TreasuryAsset{AssetId: a.AssetID, PayoutBalance: a.PayoutBalance, Pending: a.Pending.String(), PendingCount: a.PendingCount,
			Reserved: a.Reserved.String(), InFlight: a.InFlight.String(), InternalInFlight: a.InternalInFlight.String(), RefundOverlap: a.RefundOverlap.String(), Headroom: a.Headroom, Issues: a.Issues})
	}
	for _, w := range report.Wallets {
		wallet := types.TreasuryWallet{Address: w.Address, Roles: w.Roles, Balances: make([]types.TreasuryBalance, 0, len(w.Balances))}
		for _, b := range w.Balances {
			wallet.Balances = append(wallet.Balances, types.TreasuryBalance{AssetId: b.AssetID, Quantity: b.Quantity, QueriedAt: b.QueriedAt, ErrorCode: b.ErrorCode})
		}
		data.Wallets = append(data.Wallets, wallet)
	}
	return &types.AdminTreasuryResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
