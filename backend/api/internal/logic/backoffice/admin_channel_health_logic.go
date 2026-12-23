// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/zeromicro/go-zero/core/logx"
)

type AdminChannelHealthLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminChannelHealthLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminChannelHealthLogic {
	return &AdminChannelHealthLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AdminChannelHealthLogic) AdminChannelHealth() (resp *types.AdminChannelHealthResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx
	reviews, err := s.Backoffice.AdminChannelReviews(l.ctx, a.Actor)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	source, rates, err := s.ChainAssets.QuoteHealth(l.ctx, now)
	if err != nil {
		l.Errorf("admin channel health: %s rates unavailable: %v", source, err)
	}
	listeners := map[string]*chainreceipt.ListenerRuntime{
		chainassets.SolanaDevnet: s.SolanaListener, chainassets.BaseSepolia: s.BaseListener,
		chainassets.TONTestnet: s.TONListener, chainassets.TRONNile: s.TRONListener,
	}
	data := types.AdminChannelHealthData{AsOf: now.UnixMilli(), RateSource: source}
	for _, n := range s.ChainAssets.Catalog() {
		listener, ok := listeners[n.ID]
		if !ok {
			continue
		}
		review := reviews[n.ID]
		ch := types.AdminChannel{
			NetworkId: n.ID, EndpointConfigured: n.Enabled,
			Polls: []types.AdminChannelPoll{}, Rates: []types.AdminChannelRate{},
			DueCount: review.Count, OrderIdx: review.OrderIdx, QuoteIdx: review.QuoteIdx, EventIdx: review.EventIdx,
		}
		if review.Count > 0 {
			ch.OldestDueAt = review.OldestDueAt.UnixMilli()
		}
		for _, asset := range n.Assets {
			if state, configured := rates[asset.ID]; configured {
				ch.Rates = append(ch.Rates, types.AdminChannelRate{Symbol: asset.Symbol, State: state})
			}
		}
		for _, p := range listener.Health(now) {
			poll := types.AdminChannelPoll{Task: p.Task, Asset: p.Asset, State: p.State}
			if !p.CheckedAt.IsZero() {
				poll.CheckedAt = p.CheckedAt.UnixMilli()
			}
			if !p.LastSuccessAt.IsZero() {
				poll.LastSuccessAt = p.LastSuccessAt.UnixMilli()
			}
			if !p.LastFailureAt.IsZero() {
				poll.LastFailureAt = p.LastFailureAt.UnixMilli()
			}
			ch.Polls = append(ch.Polls, poll)
		}
		data.Channels = append(data.Channels, ch)
	}
	return &types.AdminChannelHealthResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
