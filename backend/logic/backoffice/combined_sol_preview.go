package backoffice

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
)

func (s *Service) CanPreviewCombinedSol(row model.MerchantOrder, chain *chainassets.Service, asset string) bool {
	return s.localPaymentsEnabled && row.State == OrderOpen && row.AmountUsd.GreaterThan(decimal.New(1, -2)) &&
		slices.Contains(strings.Split(row.Methods, ","), OrderCombined) && (asset == chainassets.SolanaDevnetSOL || asset == chainassets.SolanaDevnetUSDC) && chain.SupportsMerchantSol(asset)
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
	principal, err := transfer.ParseAmount(balance)
	if err != nil || principal.GreaterThanOrEqual(row.AmountUsd) {
		return empty, apperror.New(apperror.InvalidArgument, errors.New("balance share must be positive and below the order total"))
	}
	if err = s.checkMerchantQuotePayer(ctx, row, actor); err != nil {
		return empty, err
	}
	idx, err := s.Idx(OrderRealm, row.Id)
	if err != nil {
		return empty, err
	}
	remainder := row.AmountUsd.Sub(principal)
	q, err := chain.EstimateCombinedSol(ctx, actor.UserID, asset, idx, remainder.StringFixed(2), wallet)
	if err != nil {
		return empty, err
	}
	required := principal.Add(q.FailureCapUSD)
	err = s.accounts.CheckAvailableUSD(ctx, actor.UserID, required)
	var app *apperror.Error
	if err != nil && (!errors.As(err, &app) || app.Code != apperror.InsufficientBalance) {
		return empty, err
	}
	q.ExpiresAt = min(q.ExpiresAt, row.ExpiresAt.UnixMilli())
	if time.Now().UnixMilli() >= q.ExpiresAt {
		return empty, apperror.New(apperror.Conflict, errors.New("combined quote expired"))
	}
	result := CombinedSolPreview{OrderIdx: idx, OrderUSD: row.AmountUsd, BalanceUSD: principal, ChainUSD: remainder, RequiredUSD: required, Estimate: q, InsufficientUSD: err != nil}
	if !includeOffer || result.InsufficientUSD || q.InsufficientAsset {
		return result, nil
	}
	snapshot := q.Snapshot
	if asset == chainassets.SolanaDevnetUSDC && snapshot.SolBlockhashSlot <= 0 {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("missing USDC quote blockhash slot"))
	}
	snapshot.ExpiresAt = q.ExpiresAt
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return empty, err
	}
	expires := time.UnixMilli(q.ExpiresAt).UTC()
	res, err := s.store.conn.ExecCtx(ctx, `INSERT INTO merchant_combined_sol_quote(quote_idx,order_id,payer_id,balance_usd,failure_cap_usd,snapshot_json,state,expires_at)
 SELECT ?,?,?,?,?,?,?,? FROM DUAL WHERE UTC_TIMESTAMP(3)<?`, snapshot.QuoteIdx, row.Id, actor.UserID, principal, q.FailureCapUSD, string(raw), combinedOffered, expires, expires)
	if err = combinedOneRow(res, err); err != nil {
		return empty, err
	}
	result.QuoteIdx = snapshot.QuoteIdx
	return result, nil
}
