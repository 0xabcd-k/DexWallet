package checkout

import (
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func tonWalletProof(a types.TonSurplusAccess) bo.TONSurplusAccess {
	return bo.TONSurplusAccess{Wallet: a.Wallet, PublicKey: a.PublicKey, Until: a.ReadUntil, Signature: a.ReadSignature}
}
func tonSurplusItem(v bo.TONSurplus) types.TonSurplusItem {
	nano := func(n int64) string { return strconv.FormatInt(n, 10) }
	d := types.TonSurplusItem{AssetId: chainassets.TONTestnetNative, EventIdx: v.EventIdx, Incoming: v.Incoming, Wallet: v.Wallet, Collector: v.Collector, Outgoing: v.Outgoing, Responsibility: v.Responsibility, State: v.State, ExcessNano: v.Excess, PendingNano: v.Pending, ChargedNano: nano(v.Charged), SentNano: v.Sent}
	if v.Sent != "" {
		d.GainNano = nano(v.Gain)
	}
	if v.LastFee.Valid {
		d.LastFeeNano = nano(v.LastFee.Int64)
	}
	if v.QuoteIdx != "" {
		d.QuoteIdx, d.Sponsor, d.PublicKey, d.ValidUntil = v.QuoteIdx, v.Sponsor, v.PublicKey, v.ValidUntil
		d.BudgetNano, d.TotalCapNano, d.SendNano, d.EstimatedGainNano = nano(v.Budget), nano(v.TotalCap), nano(v.Send), nano(v.EstimatedGain)
	}
	return d
}
