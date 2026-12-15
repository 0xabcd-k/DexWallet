package backoffice

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/zeromicro/go-zero/core/stores/sqlx"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
)

func (s *Service) CanPreviewCombinedTON(row model.MerchantOrder, chain *chainassets.Service) bool {
	return s.canSplitOrder(row) && chain.SupportsMerchantTONPreview()
}

type CombinedTONPreview struct {
	combinedSplit
	QuoteIdx        string
	Estimate        chainassets.MerchantTONPreview
	RequiredUSD     decimal.Decimal
	InsufficientUSD bool
}

func (s *Service) PreviewCombinedTON(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, balance, wallet string, offer bool) (CombinedTONPreview, error) {
	var out CombinedTONPreview
	row, err := s.Checkout(ctx, token)
	if err != nil {
		return out, err
	}
	if !s.CanPreviewCombinedTON(row, chain) || offer && !chain.SupportsMerchantTONExecution() {
		return out, apperror.New(apperror.Unprocessable, nil)
	}
	out.combinedSplit, err = s.splitOrder(ctx, row, actor, balance)
	if err != nil {
		return out, err
	}
	// Estimate change on the TON shortfall without issuing a single-asset fee offer.
	q, err := chain.PreviewMerchantTON(ctx, actor.UserID, out.OrderIdx, out.ChainUSD, wallet, row.ExpiresAt, true)
	if err != nil {
		return out, err
	}
	out.Estimate = q
	if !offer {
		out.Estimate.Execution = nil
	}
	// Both caps were independently rounded down to cents at the order rate.
	out.RequiredUSD = out.BalanceUSD.Add(decimal.RequireFromString(q.FailureBudgetUSD)).Add(decimal.RequireFromString(q.ChangeBudgetUSD))
	if !offer {
		out.InsufficientUSD, err = s.checkSplitFunding(ctx, actor.UserID, out.RequiredUSD, q.ExpiresAt)
		return out, err
	}
	q.Execution.CombinedBalanceUSD = out.BalanceUSD.StringFixed(2)
	ref, err := s.saveTONFeeOffer(ctx, row.Id, actor.UserID, q.ExpiresAt, q.FailureBudgetUSD, q.ChangeBudgetUSD, q, q.Execution)
	out.QuoteIdx, out.InsufficientUSD = ref.QuoteIdx, ref.InsufficientUSD
	return out, err
}

// Only the original payer can recover the reserved W5 terms. Repricing after a
// lost response could change the asset total or one of the two fee limits.
func (s *Service) PrepareCombinedTON(ctx context.Context, actor user.Actor, token, idx string) (CombinedTONPreview, error) {
	var out CombinedTONPreview
	r, err := s.reservedTON(ctx, actor, token, idx)
	if err != nil {
		return out, err
	}
	q := &out.Estimate
	if err = json.Unmarshal([]byte(r.SnapshotJson), q); err != nil {
		return out, err
	}
	if q.Execution == nil || q.Execution.AssetID != chainassets.TONTestnetNative || q.Execution.QuoteIdx != idx || q.Execution.CombinedBalanceUSD != r.CombinedBalanceUsd.StringFixed(2) || q.ExpiresAt != r.ExpiresAt.UnixMilli() || time.Now().UnixMilli() >= q.ExpiresAt {
		return out, apperror.New(apperror.Conflict, nil)
	}
	out.OrderIdx, out.QuoteIdx = q.OrderIdx, idx
	out.BalanceUSD, out.ChainUSD = r.CombinedBalanceUsd, decimal.RequireFromString(q.AmountUSD)
	out.OrderUSD = out.BalanceUSD.Add(out.ChainUSD)
	out.RequiredUSD = out.BalanceUSD.Add(decimal.RequireFromString(q.FailureBudgetUSD)).Add(decimal.RequireFromString(q.ChangeBudgetUSD))
	return out, nil
}

func (s *Service) reservedTON(ctx context.Context, actor user.Actor, token, idx string) (model.MerchantTonFeeQuote, error) {
	var r model.MerchantTonFeeQuote
	if !orderToken.MatchString(idx) || !orderToken.MatchString(token) {
		return r, apperror.New(apperror.InvalidArgument, nil)
	}

	err := s.store.conn.QueryRowCtx(ctx, &r, `SELECT t.* FROM merchant_ton_fee_quote t JOIN merchant_order m ON m.combined_ton_id=t.id AND m.ton_quote_idx=t.quote_idx AND m.id=t.order_id
	WHERE m.share_token=? AND t.quote_idx=? AND t.payer_id=? AND m.state=? AND t.active_slot=1 AND t.expires_at>UTC_TIMESTAMP(3) AND m.expires_at>UTC_TIMESTAMP(3)`, token, idx, actor.UserID, OrderProcessing)
	if errors.Is(err, sqlx.ErrNotFound) {
		return r, apperror.New(apperror.NotFound, err)
	}
	if err != nil {
		return r, err
	}
	return r, nil
}

func (s *Service) CanPreviewCombinedTONUSDT(row model.MerchantOrder, chain *chainassets.Service) bool {
	return s.canSplitOrder(row) && chain.SupportsMerchantTONUSDTPreview()
}

type CombinedTONUSDTPreview struct {
	combinedSplit
	QuoteIdx                           string
	Estimate                           chainassets.MerchantTONUSDTPreview
	FailureUSD, ChangeUSD, RequiredUSD decimal.Decimal
	InsufficientUSD                    bool
}

func (s *Service) PreviewCombinedTONUSDT(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, balance, wallet string, offer bool) (CombinedTONUSDTPreview, error) {
	var out CombinedTONUSDTPreview
	row, err := s.Checkout(ctx, token)
	if err != nil {
		return out, err
	}
	if !s.CanPreviewCombinedTONUSDT(row, chain) || offer && !chain.SupportsCombinedTONExecution(chainassets.TONDepositTestUSDT) {
		return out, apperror.New(apperror.Unprocessable, nil)
	}
	out.combinedSplit, err = s.splitOrder(ctx, row, actor, balance)
	if err != nil {
		return out, err
	}
	q, err := chain.PreviewMerchantTONUSDT(ctx, actor.UserID, out.OrderIdx, out.ChainUSD, wallet, row.ExpiresAt, true)
	if err != nil {
		return out, err
	}
	out.Estimate = q
	out.FailureUSD, out.ChangeUSD = tonUSDTFeeCaps(q)
	out.RequiredUSD = out.BalanceUSD.Add(out.FailureUSD).Add(out.ChangeUSD)
	if !offer {
		out.Estimate.Execution = nil
		out.InsufficientUSD, err = s.checkSplitFunding(ctx, actor.UserID, out.RequiredUSD, q.ExpiresAt)
		return out, err
	}
	q.Execution.CombinedBalanceUSD = out.BalanceUSD.StringFixed(2)
	ref, err := s.saveTONUSDTFeeOffer(ctx, row.Id, actor.UserID, q, out.FailureUSD, out.ChangeUSD)
	out.QuoteIdx, out.InsufficientUSD = ref.QuoteIdx, ref.InsufficientUSD
	return out, err
}

func (s *Service) PrepareCombinedTONUSDT(ctx context.Context, actor user.Actor, token, idx string) (CombinedTONUSDTPreview, error) {
	var out CombinedTONUSDTPreview
	r, err := s.reservedTON(ctx, actor, token, idx)
	if err != nil {
		return out, err
	}
	var q TONUSDTFeeOffer
	if err = json.Unmarshal([]byte(r.SnapshotJson), &q); err != nil {
		return out, err
	}
	v := q.Execution
	if q.AssetID != chainassets.TONDepositTestUSDT || v == nil || v.AssetID != q.AssetID || v.QuoteIdx != idx || v.CombinedBalanceUSD != r.CombinedBalanceUsd.StringFixed(2) || q.ExpiresAt != r.ExpiresAt.UnixMilli() || time.Now().UnixMilli() >= q.ExpiresAt {
		return out, apperror.New(apperror.Conflict, nil)
	}
	out.Estimate = q.MerchantTONUSDTPreview
	out.OrderIdx, out.QuoteIdx = q.OrderIdx, idx
	out.BalanceUSD, out.ChainUSD = r.CombinedBalanceUsd, decimal.RequireFromString(q.AmountUSD)
	out.OrderUSD = out.BalanceUSD.Add(out.ChainUSD)
	out.FailureUSD, out.ChangeUSD = decimal.RequireFromString(q.FailureBudgetUSD), decimal.RequireFromString(q.ChangeBudgetUSD)
	out.RequiredUSD = out.BalanceUSD.Add(out.FailureUSD).Add(out.ChangeUSD)
	return out, nil
}
