package backoffice

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
)

func (s *Service) CanPreviewTON(row model.MerchantOrder, chain *chainassets.Service) bool {
	return s.chainOrderOpen(row) && chain.SupportsMerchantTONPreview()
}

type TONFeeOffer struct {
	chainassets.MerchantTONPreview
	QuoteIdx        string
	InsufficientUSD bool
}

func (s *Service) PreviewMerchantTON(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, wallet string, includeOffer bool) (TONFeeOffer, error) {
	var offer TONFeeOffer
	row, err := s.chainOrderForPreview(ctx, actor, token, chain.SupportsMerchantTONPreview())
	if err != nil {
		return offer, err
	}
	order, err := s.Idx(OrderRealm, row.Id)
	if err != nil {
		return offer, err
	}
	q, err := chain.PreviewMerchantTON(ctx, actor.UserID, order, row.AmountUsd, wallet, row.ExpiresAt, includeOffer)
	if err != nil {
		return offer, err
	}
	offer.MerchantTONPreview = q
	if !includeOffer {
		return offer, nil
	}
	total := decimal.RequireFromString(q.FailureBudgetUSD).Add(decimal.RequireFromString(q.ChangeBudgetUSD))
	if total.IsPositive() {
		if err = s.accounts.CheckAvailableUSD(ctx, actor.UserID, total); err != nil {
			var issue *apperror.Error
			if errors.As(err, &issue) && issue.Code == apperror.InsufficientBalance {
				offer.InsufficientUSD = true
				return offer, nil
			}
			return offer, err
		}
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return offer, err
	}
	idx := hex.EncodeToString(nonce[:])
	if q.Execution != nil {
		q.Execution.QuoteIdx = idx
	}
	snapshot, err := json.Marshal(q)
	if err != nil {
		return offer, err
	}
	expires := time.UnixMilli(q.ExpiresAt).UTC()
	res, err := s.store.conn.ExecCtx(ctx, `INSERT INTO merchant_ton_fee_quote(quote_idx,order_id,payer_id,snapshot_json,expires_at)
 SELECT ?,?,?,?,? FROM DUAL WHERE UTC_TIMESTAMP(3) < ?`, idx, row.Id, actor.UserID, string(snapshot), expires, expires)
	if err != nil {
		return offer, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return offer, err
	}
	if n != 1 {
		return offer, apperror.New(apperror.Conflict, nil)
	}
	offer.QuoteIdx = idx
	return offer, nil
}

func (s *Service) CanPreviewTONUSDT(row model.MerchantOrder, chain *chainassets.Service) bool {
	return s.chainOrderOpen(row) && chain.SupportsMerchantTONUSDTPreview()
}

func (s *Service) PreviewMerchantTONUSDT(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, wallet string, includeChange bool) (chainassets.MerchantTONUSDTPreview, error) {
	var empty chainassets.MerchantTONUSDTPreview
	row, err := s.chainOrderForPreview(ctx, actor, token, chain.SupportsMerchantTONUSDTPreview())
	if err != nil {
		return empty, err
	}
	order, err := s.Idx(OrderRealm, row.Id)
	if err != nil {
		return empty, err
	}
	return chain.PreviewMerchantTONUSDT(ctx, actor.UserID, order, row.AmountUsd, wallet, row.ExpiresAt, includeChange)
}
