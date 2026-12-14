package backoffice

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
)

func (s *Service) CanPreviewCombinedSol(row model.MerchantOrder, chain *chainassets.Service, asset string) bool {
	return s.canSplitOrder(row) && chain.SupportsMerchantSol(asset)
}

type CombinedSolPreview struct {
	OrderIdx, QuoteIdx                          string
	OrderUSD, BalanceUSD, ChainUSD, RequiredUSD decimal.Decimal
	Estimate                                    chainassets.CombinedSolEstimate
	InsufficientUSD                             bool
}

func (s *Service) PreviewCombinedSol(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, balance, wallet, asset string, includeOffer bool) (CombinedSolPreview, error) {
	var empty CombinedSolPreview
	row, err := s.Checkout(ctx, token)
	if err != nil {
		return empty, err
	}
	if !s.CanPreviewCombinedSol(row, chain, asset) {
		return empty, apperror.New(apperror.Unprocessable, nil)
	}
	split, err := s.splitOrder(ctx, row, actor, balance)
	if err != nil {
		return empty, err
	}
	q, err := chain.EstimateCombinedSol(ctx, actor.UserID, asset, split.OrderIdx, split.ChainUSD.StringFixed(2), wallet)
	if err != nil {
		return empty, err
	}
	required := split.BalanceUSD.Add(q.FailureCapUSD)
	q.ExpiresAt = min(q.ExpiresAt, row.ExpiresAt.UnixMilli())
	insufficient, err := s.checkSplitFunding(ctx, actor.UserID, required, q.ExpiresAt)
	if err != nil {
		return empty, err
	}
	result := CombinedSolPreview{OrderIdx: split.OrderIdx, OrderUSD: split.OrderUSD, BalanceUSD: split.BalanceUSD, ChainUSD: split.ChainUSD, RequiredUSD: required, Estimate: q, InsufficientUSD: insufficient}
	if !includeOffer || result.InsufficientUSD || q.InsufficientAsset {
		return result, nil
	}
	snapshot := q.Snapshot
	if asset != chainassets.SolanaDevnetSOL && snapshot.SolBlockhashSlot <= 0 {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("missing SPL quote blockhash slot"))
	}
	snapshot.ExpiresAt = q.ExpiresAt
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return empty, err
	}
	expires := time.UnixMilli(q.ExpiresAt).UTC()
	res, err := s.store.conn.ExecCtx(ctx, `INSERT INTO merchant_combined_sol_quote(quote_idx,order_id,payer_id,balance_usd,failure_cap_usd,snapshot_json,state,expires_at)
 SELECT ?,?,?,?,?,?,?,? FROM DUAL WHERE UTC_TIMESTAMP(3)<?`, snapshot.QuoteIdx, row.Id, actor.UserID, split.BalanceUSD, q.FailureCapUSD, string(raw), combinedOffered, expires, expires)
	if err = combinedOneRow(res, err); err != nil {
		return empty, err
	}
	result.QuoteIdx = snapshot.QuoteIdx
	return result, nil
}
