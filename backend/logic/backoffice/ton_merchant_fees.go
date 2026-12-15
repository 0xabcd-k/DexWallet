package backoffice

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	TONFeesReserved = "reserved"
	TONFeesReleased = "released"
)

type TONFeeConsent struct{ AssetID, FailureUSD, ChangeUSD, BalanceUSD string }
type TONFeeState struct {
	State     string
	ExpiresAt int64
}

func (s *Service) ReserveMerchantTONFees(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, idx string, grant TONFeeConsent) (TONFeeState, error) {
	var state TONFeeState
	if !orderToken.MatchString(idx) || !orderToken.MatchString(token) {
		return state, apperror.New(apperror.InvalidArgument, nil)
	}
	row, err := s.Checkout(ctx, token)
	if err != nil {
		return state, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		u, err := s.users.CheckActorInSession(ctx, tx, actor)
		if err != nil {
			return err
		}
		conn := sqlx.NewSqlConnFromSession(tx)
		order, active, err := lockOrderForPayment(ctx, conn, row.Id, token)
		if err != nil {
			return err
		}
		var r model.MerchantTonFeeQuote
		err = tx.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_ton_fee_quote WHERE quote_idx=? AND payer_id=? AND order_id=? FOR UPDATE", idx, u.Id, order.Id)
		if errors.Is(err, sqlx.ErrNotFound) {
			return apperror.New(apperror.NotFound, err)
		}
		if err != nil {
			return err
		}
		if r.ReturnEventId.Valid {
			return apperror.New(apperror.Conflict, nil)
		}
		var q struct {
			AssetID, AmountUSD, FailureBudgetUSD, ChangeBudgetUSD string
		}
		if err = json.Unmarshal([]byte(r.SnapshotJson), &q); err != nil {
			return err
		}
		// Native offers written before token fee support have no asset discriminator.
		asset := q.AssetID
		if asset == "" {
			asset = chainassets.TONTestnetNative
		}
		consentAsset := grant.AssetID
		if consentAsset == "" {
			consentAsset = chainassets.TONTestnetNative
		}
		combined := r.CombinedBalanceUsd.IsPositive()
		if combined != (grant.BalanceUSD != "") || combined && (asset != chainassets.TONTestnetNative || grant.BalanceUSD != r.CombinedBalanceUsd.StringFixed(2)) {
			return apperror.New(apperror.Conflict, errors.New("TON balance consent differs from this quote"))
		}
		if consentAsset != asset || grant.FailureUSD != q.FailureBudgetUSD || grant.ChangeUSD != q.ChangeBudgetUSD {
			return apperror.New(apperror.Conflict, errors.New("TON fee consent differs from this quote"))
		}
		state.ExpiresAt = r.ExpiresAt.UnixMilli()
		if r.AcceptedAt.Valid {
			state.State = deposit.Accepted
			return nil
		}
		if r.ReleasedAt.Valid {
			state.State = TONFeesReleased
			return nil
		}
		var clock struct {
			Now time.Time `db:"now_utc"`
		}
		if err = tx.QueryRowCtx(ctx, &clock, "SELECT UTC_TIMESTAMP(3) AS now_utc"); err != nil {
			return err
		}
		now := clock.Now
		if r.ReservedAt.Valid {
			state.State = TONFeesReserved
			if now.Before(r.ExpiresAt) {
				return nil
			}
			state.State = TONFeesReleased
			return s.releaseUnsignedTONFees(ctx, tx, r, am.HoldNotExecuted)
		}
		enabled := (asset == chainassets.TONTestnetNative && s.CanPreviewTON(order, chain)) ||
			(asset == chainassets.TONDepositTestUSDT && s.CanPreviewTONUSDT(order, chain))
		if combined {
			enabled = s.canSplitOrder(order) && chain.SupportsMerchantTONExecution() && !order.CombinedTonId.Valid
		}
		if !active || !enabled || order.AmountUsd.Sub(r.CombinedBalanceUsd).StringFixed(2) != q.AmountUSD || !now.Before(r.ExpiresAt) || !now.Before(order.ExpiresAt) {
			return apperror.New(apperror.Conflict, nil)
		}
		policy, _, err := transfer.ReadPolicy(ctx, conn, u)
		if err != nil {
			return err
		}
		if err = policy.CheckOutgoing(order.AmountUsd); err != nil {
			return err
		}
		// The payer and order locks serialize offers for this pair, including zero-dollar grants.
		var previous model.MerchantTonFeeQuote
		err = tx.QueryRowCtx(ctx, &previous, "SELECT * FROM merchant_ton_fee_quote WHERE payer_id=? AND order_id=? AND active_slot=1 FOR UPDATE", u.Id, order.Id)
		switch {
		case err == nil:
			if now.Before(previous.ExpiresAt) {
				return apperror.New(apperror.Conflict, errors.New("another TON fee reservation is active"))
			}
			if err = s.releaseUnsignedTONFees(ctx, tx, previous, am.HoldNotExecuted); err != nil {
				return err
			}
		case !errors.Is(err, sqlx.ErrNotFound):
			return err
		}
		hold := func(kind account.BusinessType, cap string) (sql.NullInt64, error) {
			amount := decimal.RequireFromString(cap)
			if amount.IsZero() {
				return sql.NullInt64{}, nil
			}
			id, err := s.accounts.Hold(ctx, tx, account.HoldRequest{UserID: u.Id, BusinessID: r.Id, BusinessType: kind, Amount: amount})
			if errors.Is(err, account.ErrInsufficientBalance) {
				return sql.NullInt64{}, apperror.New(apperror.InsufficientBalance, err)
			}
			return sql.NullInt64{Int64: id, Valid: err == nil}, err
		}
		var principal sql.NullInt64
		if combined {
			principal, err = hold(account.BusinessCombinedTONPrincipal, grant.BalanceUSD)
			if err != nil {
				return err
			}
			err = combinedOneRow(tx.ExecCtx(ctx, `UPDATE merchant_order SET state=?,combined_ton_id=?,ton_quote_idx=?,base_quote_idx=NULL,sol_quote_idx=NULL,sol_payer_id=NULL,sol_accepted_at=NULL
				WHERE id=? AND state=? AND expires_at>UTC_TIMESTAMP(3)`, OrderProcessing, r.Id, idx, order.Id, OrderOpen))
			if err != nil {
				return err
			}
		}
		failure, err := hold(account.BusinessTONMerchantFailure, grant.FailureUSD)
		if err != nil {
			return err
		}
		change, err := hold(account.BusinessTONMerchantChange, grant.ChangeUSD)
		if err != nil {
			return err
		}
		res, err := tx.ExecCtx(ctx, "UPDATE merchant_ton_fee_quote SET principal_hold_id=?,failure_hold_id=?,change_hold_id=?,reserved_at=UTC_TIMESTAMP(3),active_slot=1 WHERE id=? AND expires_at>UTC_TIMESTAMP(3)", principal, failure, change, r.Id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return apperror.New(apperror.Conflict, nil)
		}
		state.State = TONFeesReserved
		return nil
	})
	return state, err
}

func (s *Service) ReleaseMerchantTONFees(ctx context.Context, actor user.Actor, token, idx string) (TONFeeState, error) {
	var state TONFeeState
	if !orderToken.MatchString(idx) || !orderToken.MatchString(token) {
		return state, apperror.New(apperror.InvalidArgument, nil)
	}
	order, err := s.Checkout(ctx, token)
	if err != nil {
		return state, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		u, err := s.users.CheckActorInSession(ctx, tx, actor)
		if err != nil {
			return err
		}
		if _, _, err = lockOrderForPayment(ctx, sqlx.NewSqlConnFromSession(tx), order.Id, token); err != nil {
			return err
		}
		var r model.MerchantTonFeeQuote
		err = tx.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_ton_fee_quote WHERE quote_idx=? AND payer_id=? AND order_id=? FOR UPDATE", idx, u.Id, order.Id)
		if errors.Is(err, sqlx.ErrNotFound) {
			return apperror.New(apperror.NotFound, err)
		}
		if err != nil {
			return err
		}
		if !r.ReservedAt.Valid {
			return apperror.New(apperror.Conflict, nil)
		}
		state = TONFeeState{TONFeesReleased, r.ExpiresAt.UnixMilli()}
		if r.ReleasedAt.Valid {
			return nil
		}
		return s.releaseUnsignedTONFees(ctx, tx, r, am.HoldCancelled)
	})
	return state, err
}

// Only unsigned reservations may be released here.
func (s *Service) releaseUnsignedTONFees(ctx context.Context, tx sqlx.Session, r model.MerchantTonFeeQuote, reason string) error {
	if !r.ActiveSlot.Valid || r.ActiveSlot.Int64 != 1 {
		return apperror.New(apperror.Conflict, nil)
	}
	if r.PrincipalHoldId.Valid {
		if err := combinedOneRow(tx.ExecCtx(ctx, "UPDATE merchant_order SET state=?,combined_ton_id=NULL,ton_quote_idx=NULL WHERE id=? AND state=? AND combined_ton_id=? AND ton_quote_idx=?", OrderOpen, r.OrderId, OrderProcessing, r.Id, r.QuoteIdx)); err != nil {
			return err
		}
	}
	for _, h := range []sql.NullInt64{r.PrincipalHoldId, r.FailureHoldId, r.ChangeHoldId} {
		if h.Valid {
			if _, err := s.accounts.Release(ctx, tx, h.Int64, reason); err != nil {
				return err
			}
		}
	}
	_, err := tx.ExecCtx(ctx, "UPDATE merchant_ton_fee_quote SET active_slot=NULL,released_at=UTC_TIMESTAMP(3) WHERE id=?", r.Id)
	return err
}

// Release one expired, unsigned reservation per transaction; replicas skip busy rows.
func (s *Service) ExpireMerchantTONFees(ctx context.Context) (bool, error) {
	var found bool
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var r model.MerchantTonFeeQuote
		err := tx.QueryRowCtx(ctx, &r, "SELECT t.* FROM merchant_ton_fee_quote t JOIN merchant_order m ON m.id=t.order_id WHERE t.active_slot=1 AND t.expires_at<=UTC_TIMESTAMP(3) ORDER BY t.expires_at,t.id LIMIT 1 FOR UPDATE SKIP LOCKED")
		if errors.Is(err, sqlx.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		return s.releaseUnsignedTONFees(ctx, tx, r, am.HoldNotExecuted)
	})
	return found, err
}
