package checkout

import (
	"context"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
)

func baseReturnService(ctx context.Context, s *svc.ServiceContext) (*deposit.BaseReturns, user.Actor, error) {
	a, err := httpapi.Authorized(ctx)
	if err != nil {
		return nil, user.Actor{}, err
	}
	if s.Backoffice != nil {
		if r := s.Backoffice.CombinedBaseReturns(); r != nil {
			return r, a.Actor, nil
		}
	}
	return nil, a.Actor, apperror.New(apperror.ServiceUnavailable, nil)
}

func baseReturnList(ctx context.Context, s *deposit.BaseReturns, payer int64, share string) (*types.CombinedBaseReturnsResponse, error) {
	rows, err := s.List(ctx, payer, share)
	if err != nil {
		return nil, err
	}
	items := make([]types.CombinedBaseReturnData, 0, len(rows))
	for _, r := range rows {
		attempts, err := s.Attempts(ctx, r)
		if err != nil {
			return nil, err
		}
		v := types.CombinedBaseReturnData{IncomingHash: r.Hash, AssetId: r.AssetID, RefundAddress: r.From, State: baseReturnState(r, attempts, time.Now()), Responsibility: r.Responsibility, UsedWei: r.UsedWei, Attempts: []types.CombinedBaseReturnAttempt{}}
		if r.AssetID == baseusdc.AssetID {
			v.UsdcAtoms = r.Amount
		} else {
			v.AmountWei = r.Amount
		}
		for _, p := range attempts {
			v.Attempts = append(v.Attempts, types.CombinedBaseReturnAttempt{Hash: p.Hash, State: p.State, FeeWei: p.Cost, Decision: p.Decision})
		}
		if r.FeeQuoteIdx.Valid {
			v.FeeQuoteIdx = r.FeeQuoteIdx.String
			v.FeeCapUsd = r.FeeCapUsd.Decimal.StringFixed(2)
			v.FeeCapWei = r.FeeCapWei
			v.UsdPerEth = r.UsdPerEth.Decimal.String()
			v.ExpiresAt = r.QuoteExpiresAt.Time.UnixMilli()
		}
		if r.ChargedUsd.Valid {
			v.ChargedUsd = r.ChargedUsd.Decimal.StringFixed(2)
		}
		items = append(items, v)
	}
	return &types.CombinedBaseReturnsResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: types.CombinedBaseReturnsData{Items: items}}, nil
}

const (
	baseRefundReview       = "review"
	baseRefundNeedsConsent = "needs_consent"
	baseRefundAuthorized   = "authorized"
	baseRefundSigned       = "signed"
	baseRefundPayoutReview = "payout_review"
	baseRefundFailed       = "refund_failed"
	baseRefundRetryPending = "retry_pending"
	baseRefundExhausted    = "exhausted"
	baseRefundReturned     = "returned"
)

func baseReturnState(r deposit.BaseReturn, attempts []deposit.BaseReturnAttempt, now time.Time) string {
	if r.ReturnedAt.Valid {
		return baseRefundReturned
	}
	if len(attempts) > 0 {
		last := attempts[len(attempts)-1]
		if last.State == chainsend.BaseFailed {
			if last.Decision == "" {
				return baseRefundFailed
			}
			if r.Responsibility == bm.CombinedReturnPayer && r.UsedWei == r.FeeCapWei {
				return baseRefundExhausted
			}
			return baseRefundRetryPending
		}
		if last.Recovery == chainsend.RecoveryReview || last.Recovery == chainsend.RecoveryFailed {
			return baseRefundPayoutReview
		}
		return baseRefundSigned
	}
	if r.Responsibility == bm.CombinedReturnPlatform || r.AuthorizedAt.Valid && r.QuoteExpiresAt.Time.After(now) {
		return baseRefundAuthorized
	}
	if r.Responsibility == bm.CombinedReturnPayer {
		return baseRefundNeedsConsent
	}
	return baseRefundReview
}
