package checkout

import (
	"context"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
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
	return bo.SurplusAccess{Wallet: a.Wallet, Signature: a.ReadSignature, Until: a.ReadUntil}
}

func surplusItem(v bo.AppSurplus) types.SolSurplusItem {
	d := types.SolSurplusItem{
		EventIdx: v.EventIdx, Incoming: v.Incoming.Signature, Instruction: v.Incoming.Instruction, Wallet: v.Wallet, Collector: v.Collector,
		State: v.State, Responsibility: v.Responsibility, ExcessLamports: v.Excess, PendingLamports: v.Pending,
		ChargedLamports: strconv.FormatInt(v.ChargedLamports, 10), Outgoing: v.Outgoing, SentLamports: v.Sent,
	}
	if v.LastFee.Valid {
		d.LastFeeLamports = strconv.FormatInt(v.LastFee.Int64, 10)
	}
	if q := v.Quote; q != nil {
		d.QuoteIdx = v.QuoteIdx
		d.Sponsor = q.Sponsor
		d.FeeLamports = strconv.FormatInt(q.NetworkFee, 10)
		d.TotalCapLamports = strconv.FormatInt(q.TotalCap, 10)
		d.NetLamports = q.Net
		d.ValidUntil = q.ValidUntil
	}
	return d
}
