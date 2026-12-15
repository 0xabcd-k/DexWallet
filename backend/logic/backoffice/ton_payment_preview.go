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

type tonFeeOfferRef struct {
	QuoteIdx        string
	InsufficientUSD bool
}

type TONFeeOffer struct {
	chainassets.MerchantTONPreview
	tonFeeOfferRef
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
	offer.tonFeeOfferRef, err = s.saveTONFeeOffer(ctx, row.Id, actor.UserID, q.ExpiresAt, q.FailureBudgetUSD, q.ChangeBudgetUSD, q, q.Execution)
	return offer, err
}

// An offer records immutable terms. Funds are held only on explicit consent in ReserveMerchantTONFees.
func (s *Service) saveTONFeeOffer(ctx context.Context, orderID, payerID, expiry int64, failureUSD, changeUSD string, terms any, execution *chainassets.DepositPreview) (tonFeeOfferRef, error) {
	var offer tonFeeOfferRef
	balance := decimal.Zero
	if execution != nil && execution.CombinedBalanceUSD != "" {
		balance = decimal.RequireFromString(execution.CombinedBalanceUSD)
	}
	total := balance.Add(decimal.RequireFromString(failureUSD)).Add(decimal.RequireFromString(changeUSD))
	if total.IsPositive() {
		if err := s.accounts.CheckAvailableUSD(ctx, payerID, total); err != nil {
			var issue *apperror.Error
			if errors.As(err, &issue) && issue.Code == apperror.InsufficientBalance {
				offer.InsufficientUSD = true
				return offer, nil
			}
			return offer, err
		}
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return offer, err
	}
	idx := hex.EncodeToString(nonce[:])
	if execution != nil {
		execution.QuoteIdx = idx
	}
	snapshot, err := json.Marshal(terms)
	if err != nil {
		return offer, err
	}
	expires := time.UnixMilli(expiry).UTC()
	res, err := s.store.conn.ExecCtx(ctx, `INSERT INTO merchant_ton_fee_quote(quote_idx,order_id,payer_id,combined_balance_usd,snapshot_json,expires_at)
 SELECT ?,?,?,?,?,? FROM DUAL WHERE UTC_TIMESTAMP(3) < ?`, idx, orderID, payerID, balance, string(snapshot), expires, expires)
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

type TONUSDTFeeOffer struct {
	chainassets.MerchantTONUSDTPreview
	AssetID, FailureBudgetUSD, ChangeBudgetUSD string
	tonFeeOfferRef                             `json:"-"`
}

func (s *Service) PreviewMerchantTONUSDT(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, wallet string, includeChange, includeOffer bool) (TONUSDTFeeOffer, error) {
	var offer TONUSDTFeeOffer
	row, err := s.chainOrderForPreview(ctx, actor, token, chain.SupportsMerchantTONUSDTPreview())
	if err != nil {
		return offer, err
	}
	order, err := s.Idx(OrderRealm, row.Id)
	if err != nil {
		return offer, err
	}
	q, err := chain.PreviewMerchantTONUSDT(ctx, actor.UserID, order, row.AmountUsd, wallet, row.ExpiresAt, includeChange || includeOffer)
	if err != nil {
		return offer, err
	}
	offer.MerchantTONUSDTPreview = q
	if !includeOffer {
		return offer, nil
	}
	failure, change := tonUSDTFeeCaps(q)
	return s.saveTONUSDTFeeOffer(ctx, row.Id, actor.UserID, q, failure, change)
}

func (s *Service) saveTONUSDTFeeOffer(ctx context.Context, orderID, payerID int64, q chainassets.MerchantTONUSDTPreview, failure, change decimal.Decimal) (TONUSDTFeeOffer, error) {
	offer := TONUSDTFeeOffer{MerchantTONUSDTPreview: q, AssetID: chainassets.TONDepositTestUSDT}
	offer.FailureBudgetUSD, offer.ChangeBudgetUSD = failure.StringFixed(2), change.StringFixed(2)
	if q.Execution != nil {
		q.Execution.TONFailureFeeCapUSD, q.Execution.TONChangeCapUSD = offer.FailureBudgetUSD, offer.ChangeBudgetUSD
	}
	var err error
	offer.tonFeeOfferRef, err = s.saveTONFeeOffer(ctx, orderID, payerID, q.ExpiresAt, offer.FailureBudgetUSD, offer.ChangeBudgetUSD, offer, q.Execution)
	return offer, err
}

// Called only after simulating the payment and the maximum possible change.
// Round each grant separately and never bill the wallet's direct TON spend twice.
func tonUSDTFeeCaps(q chainassets.MerchantTONUSDTPreview) (failure, change decimal.Decimal) {
	rate := decimal.RequireFromString(q.USDPerTON)
	unpaid := decimal.RequireFromString(q.GasBudgetTON).Sub(decimal.RequireFromString(q.WalletPaidTON))
	refund := decimal.RequireFromString(q.ChangeNetworkTON).Add(decimal.RequireFromString(q.ChangeReserveTON))
	return unpaid.Mul(rate).Truncate(2), refund.Mul(rate).Truncate(2)
}
