package checkout

import (
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func tonWalletProof(a types.TonSurplusAccess) bo.TONSurplusAccess {
	return bo.TONSurplusAccess{Asset: a.AssetId, Wallet: a.Wallet, PublicKey: a.PublicKey, Until: a.ReadUntil, Signature: a.ReadSignature}
}
func tonSurplusItem(v bo.TONSurplus) types.TonSurplusItem {
	nano := func(n int64) string { return strconv.FormatInt(n, 10) }
	d := types.TonSurplusItem{ReturnKind: v.ReturnKind, AssetId: v.Asset, EventIdx: v.EventIdx, Incoming: v.Incoming, Wallet: v.Wallet, Collector: v.Collector, Outgoing: v.Outgoing, Responsibility: v.Responsibility, State: v.State}
	token := v.Asset == chainassets.TONDepositTestUSDT
	if v.ReturnKind != "" || (token && v.QuoteIdx != "") {
		d.ExecutionEnabled = v.ExecutionEnabled
	}
	if token {
		d.ExcessAtoms, d.PendingAtoms, d.ChargedAtoms, d.SentAtoms = v.Excess, v.Pending, nano(v.Charged), v.Sent
		if v.LastFee.Valid {
			d.LastFundingNano = nano(v.LastFunding)
		}
	} else {
		d.ExcessNano, d.PendingNano, d.ChargedNano, d.SentNano = v.Excess, v.Pending, nano(v.Charged), v.Sent
		if v.Sent != "" {
			d.GainNano = nano(v.Gain)
		}
	}
	if v.LastFee.Valid {
		d.LastFeeNano = nano(v.LastFee.Int64)
	}
	if v.QuoteIdx == "" {
		return d
	}
	d.QuoteIdx, d.Sponsor, d.PublicKey, d.ValidUntil, d.BudgetNano = v.QuoteIdx, v.Sponsor, v.PublicKey, v.ValidUntil, nano(v.Budget)
	if token {
		d.TonUsd, d.UsdtUsd = v.TONUSD, v.USDTUSD
		d.EstimatedFeeNano, d.EstimatedFundingNano = nano(v.EstimatedFee), nano(v.EstimatedFunding)
		d.TotalCapAtoms, d.SendAtoms = nano(v.TotalCap), nano(v.Send)
	} else {
		d.TotalCapNano, d.SendNano, d.EstimatedGainNano = nano(v.TotalCap), nano(v.Send), nano(v.EstimatedGain)
	}
	return d
}
