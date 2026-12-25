package checkout

import (
	"context"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
)

func surplusActor(ctx context.Context, s *svc.ServiceContext) (user.Actor, error) {
	a, err := httpapi.Authorized(ctx)
	if err != nil {
		return user.Actor{}, err
	}
	if s.Backoffice == nil || !s.Backoffice.RefundsEnabled() {
		return user.Actor{}, apperror.New(apperror.ServiceUnavailable, nil)
	}
	return a.Actor, nil
}

func walletProof(a types.SolSurplusAccess) bo.SurplusAccess {
	return bo.SurplusAccess{Asset: a.AssetId, Wallet: a.Wallet, Signature: a.ReadSignature, Until: a.ReadUntil}
}

func surplusItem(v bo.AppSurplus) types.SolSurplusItem {
	d := types.SolSurplusItem{
		ExecutionEnabled: v.ExecutionEnabled, ReturnKind: v.ReturnKind, EventIdx: v.EventIdx, Incoming: v.Incoming.Signature, Instruction: v.Incoming.Instruction, Wallet: v.Wallet, Collector: v.Collector,
		State: v.State, Responsibility: v.Responsibility, AssetId: v.Asset, ExcessAtoms: v.Excess, PendingAtoms: v.Pending,
		ChargedAtoms: strconv.FormatInt(v.ChargedAtoms, 10), Outgoing: v.Outgoing, SentAtoms: v.Sent,
	}
	if v.LastFee.Valid {
		d.LastFeeLamports = strconv.FormatInt(v.LastFee.Int64, 10)
	}
	mint, token := chainassets.SolanaTokenMint(v.Asset)
	if q := v.Quote; q != nil {
		d.QuoteIdx = v.QuoteIdx
		d.Sponsor = q.Sponsor
		d.FeeLamports = strconv.FormatInt(q.NetworkFee, 10)
		d.TotalCapAtoms = strconv.FormatInt(q.TotalCap, 10)
		d.NetAtoms = q.Net
		if token {
			d.SolUsd, d.TokenUsd = q.SOLUSD, q.TokenUSD
			if v.Asset == chainassets.SolanaDevnetUSDC {
				d.UsdcUsd = q.TokenUSD
			}
			d.FundingLamports = strconv.FormatInt(q.Funding, 10)
			d.FundingCapAtoms = strconv.FormatInt(q.FundingCap, 10)
		}
		d.ValidUntil = q.ValidUntil
	}
	if token {
		d.Mint = mint
		if v.LastFee.Valid {
			d.LastFundingLamports = strconv.FormatInt(v.LastFunding, 10)
		}
	} else {
		// Existing native-only clients read the v1 lamport fields.
		d.ExcessLamports, d.PendingLamports, d.ChargedLamports = d.ExcessAtoms, d.PendingAtoms, d.ChargedAtoms
		d.SentLamports, d.NetLamports, d.TotalCapLamports = d.SentAtoms, d.NetAtoms, d.TotalCapAtoms
	}
	return d
}

func baseWalletProof(a types.BaseSurplusAccess) bo.BaseSurplusAccess {
	return bo.BaseSurplusAccess{Asset: a.AssetId, Wallet: a.Wallet, Signature: a.ReadSignature, Until: a.ReadUntil}
}

func baseSurplusItem(v bo.BaseSurplus) types.BaseSurplusItem {
	item := types.BaseSurplusItem{ReturnKind: v.ReturnKind, ExecutionEnabled: v.ExecutionEnabled, EventIdx: v.EventIdx, AssetId: v.Asset, Contract: v.Contract, LogIndex: v.LogIndex, Incoming: v.Incoming, Wallet: v.Wallet, Collector: v.Collector, State: v.State, Responsibility: v.Responsibility,
		ExcessAtoms: v.ExcessAtoms, PendingAtoms: v.PendingAtoms, ChargedAtoms: v.ChargedAtoms, Outgoing: v.Outgoing, SentAtoms: v.SentAtoms, LastFeeWei: v.LastFeeWei,
		QuoteIdx: v.QuoteIdx, Sponsor: v.Sponsor, BudgetWei: v.BudgetWei, BudgetAtoms: v.BudgetAtoms, TotalCapAtoms: v.TotalCapAtoms, NetAtoms: v.NetAtoms, ValidUntil: v.ValidUntil, EthUsd: v.ETHUSD, UsdcUsd: v.USDCUSD}
	// Native-only clients read the original wei fields.
	if v.Asset == chainassets.BaseSepoliaETH {
		item.ExcessWei, item.PendingWei, item.ChargedWei = v.ExcessAtoms, v.PendingAtoms, v.ChargedAtoms
		item.SentWei, item.TotalCapWei, item.NetWei = v.SentAtoms, v.TotalCapAtoms, v.NetAtoms
	}
	return item
}
