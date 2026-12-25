// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/config"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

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
	report, err := s.Backoffice.AdminTreasury(l.ctx, a.Actor, req.Network, req.Page, treasuryAddresses(s.Config, req.Network), s.ChainAssets)
	if err != nil {
		return nil, err
	}
	data := types.AdminTreasuryData{AsOf: report.AsOf.UnixMilli(), Network: report.Network, EndpointConfigured: report.EndpointConfigured,
		RegisteredCount: report.RegisteredCount, HasMore: report.HasMore, Assets: make([]types.TreasuryAsset, 0, len(report.Assets)), Wallets: make([]types.TreasuryWallet, 0, len(report.Wallets))}
	for _, a := range report.Assets {
		data.Assets = append(data.Assets, types.TreasuryAsset{AssetId: a.AssetID, PayoutBalance: a.PayoutBalance, Pending: a.Pending.String(), PendingCount: a.PendingCount,
			Reserved: a.Reserved.String(), InFlight: a.InFlight.String(), RefundOverlap: a.RefundOverlap.String(), Headroom: a.Headroom, Issues: a.Issues})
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

// The public request selects a network, never a recipient or node URL.
func treasuryAddresses(c config.Config, network string) []domain.TreasuryAddress {
	var out []domain.TreasuryAddress
	add := func(role, addr string) {
		if addr != "" {
			out = append(out, domain.TreasuryAddress{Address: addr, Role: role})
		}
	}
	if w := c.Withdrawal; w != nil {
		switch network {
		case chainassets.SolanaDevnet:
			add(domain.WalletWithdrawal, w.Treasury)
		case chainassets.BaseSepolia:
			add(domain.WalletWithdrawal, w.BaseETHPreviewTreasury)
		case chainassets.TRONNile:
			add(domain.WalletWithdrawal, w.NileTRXPreviewTreasury)
		case chainassets.TONTestnet:
			if w.TONPreview != nil {
				add(domain.WalletWithdrawal, w.TONPreview.Treasury)
			}
		}
	}
	if m := c.Backoffice; m != nil {
		switch network {
		case chainassets.SolanaDevnet:
			add(domain.WalletSettlement, m.DevnetSettlementTreasury)
		case chainassets.BaseSepolia:
			add(domain.WalletSettlement, m.BaseSepoliaSettlementTreasury)
		case chainassets.TRONNile:
			add(domain.WalletSettlement, m.NileSettlementTreasury)
		case chainassets.TONTestnet:
			if m.TONSettlementPreview != nil {
				add(domain.WalletSettlement, m.TONSettlementPreview.Treasury)
			}
		}
	}
	q := c.ChainAssets.DepositQuotes
	if q == nil {
		return out
	}
	deposit := func(owner, payer string) {
		add(domain.WalletCollection, owner)
		add(domain.WalletSponsor, payer)
	}
	switch network {
	case chainassets.SolanaDevnet:
		for _, v := range []*chainassets.SolanaDepositFeeConfig{q.SolanaSOL, q.SolanaUSDC, q.SolanaTestUSDT} {
			if v != nil {
				deposit(v.Recipient, v.FeePayer)
			}
		}
	case chainassets.BaseSepolia:
		for _, v := range []*chainassets.BaseDepositFeeConfig{q.BaseETH, q.BaseUSDC} {
			if v != nil {
				deposit(v.Recipient, v.FeePayer)
			}
		}
	case chainassets.TRONNile:
		for _, v := range []*chainassets.TRONDepositFeeConfig{q.TRONTRX, q.TRONTestUSDT} {
			if v != nil {
				deposit(v.Recipient, v.ResourceOwner)
			}
		}
	case chainassets.TONTestnet:
		for _, v := range []*chainassets.TONDepositFeeConfig{q.TONNative, q.TONTestUSDT} {
			if v != nil {
				deposit(v.PlatformWallet, v.PlatformWallet)
			}
		}
	}
	return out
}
