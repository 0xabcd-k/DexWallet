package config

import (
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// TreasuryAddresses shares the current server wallet roles between P07 and
// the isolated signer. Callers cannot add payment destinations.
func (c Config) TreasuryAddresses(network string) []domain.TreasuryAddress {
	var out []domain.TreasuryAddress
	add := func(role, addr string) {
		if addr != "" {
			out = append(out, domain.TreasuryAddress{Address: addr, Role: role, Network: network})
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

// Review resolves the network from the immutable request, never from the reviewer.
func (c Config) TreasuryMoveAddresses() []domain.TreasuryAddress {
	addresses := append(c.TreasuryAddresses(chainassets.SolanaDevnet), c.TreasuryAddresses(chainassets.BaseSepolia)...)
	addresses = append(addresses, c.TreasuryAddresses(chainassets.TRONNile)...)
	return append(addresses, c.TreasuryAddresses(chainassets.TONTestnet)...)
}
