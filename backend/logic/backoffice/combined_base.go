package backoffice

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	dm "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (s *Service) OfferCombinedBase(ctx context.Context, chain *chainassets.Service, actor user.Actor, asset, token, balance, wallet string) (CombinedBasePreview, error) {
	v, err := s.PreviewCombinedBase(ctx, chain, actor, asset, token, balance, wallet)
	if err != nil || v.InsufficientUSD || v.Estimate.InsufficientAsset {
		return v, err
	}
	id, err := s.Decode(OrderRealm, v.OrderIdx)
	if err != nil {
		return v, err
	}
	q, err := chain.CombinedBaseOffer(v.Estimate, v.BalanceUSD.StringFixed(2), v.ExpiresAt)
	if err != nil {
		return v, err
	}
	raw, err := json.Marshal(q)
	if err != nil {
		return v, err
	}
	expires := time.UnixMilli(v.ExpiresAt).UTC()
	err = combinedOneRow(s.store.conn.ExecCtx(ctx, `INSERT INTO merchant_combined_base_quote(quote_idx,order_id,payer_id,balance_usd,snapshot_json,state,expires_at)
		SELECT ?,?,?,?,?,?,? FROM DUAL WHERE UTC_TIMESTAMP(3)<?`, q.QuoteIdx, id, actor.UserID, v.BalanceUSD, string(raw), combinedOffered, expires, expires))
	if err == nil {
		v.Estimate.Snapshot = q
	}
	return v, err
}

type CombinedBaseAttempt struct {
	model.MerchantCombinedBaseQuote
	Quote chainassets.DepositPreview
}

func (s *Service) combinedBaseAttempt(ctx context.Context, payer int64, token, idx string) (a CombinedBaseAttempt, err error) {
	if !orderToken.MatchString(token) || !orderToken.MatchString(idx) {
		return a, apperror.New(apperror.InvalidArgument, nil)
	}
	err = s.store.conn.QueryRowCtx(ctx, &a.MerchantCombinedBaseQuote, `SELECT c.* FROM merchant_combined_base_quote c JOIN merchant_order m ON c.order_id=m.id
	  WHERE m.share_token=? AND c.payer_id=? AND c.quote_idx=?`, token, payer, idx)
	if errors.Is(err, sqlx.ErrNotFound) {
		return a, apperror.New(apperror.NotFound, err)
	}
	if err != nil {
		return a, err
	}
	q := &a.Quote
	if err = json.Unmarshal([]byte(a.SnapshotJson), q); err != nil {
		return a, err
	}
	order, err := s.Idx(OrderRealm, a.OrderId)
	if err != nil {
		return a, err
	}
	caps, err := q.BaseGasBudgets()
	if err != nil {
		return a, err
	}
	if q.QuoteIdx != idx || !chainassets.IsBaseWithdrawalAsset(q.AssetID) || q.MerchantOrderIdx != order || a.BalanceUsd.StringFixed(2) != q.CombinedBalanceUSD || a.ExpiresAt.UnixMilli() != q.ExpiresAt ||
		q.BasePaymentCapUSD != caps.PaymentUSD.StringFixed(2) || q.BaseChangeCapUSD != caps.ChangeUSD.StringFixed(2) || q.FeeFundingPending {
		return a, errors.New("combined Base terms differ from original offer")
	}
	return a, nil
}

func (s *Service) combinedBaseForAsset(ctx context.Context, payer int64, asset, token, idx string) (CombinedBaseAttempt, error) {
	a, err := s.combinedBaseAttempt(ctx, payer, token, idx)
	if err == nil && a.Quote.AssetID != asset {
		return CombinedBaseAttempt{}, apperror.New(apperror.Conflict, nil)
	}
	return a, err
}

func (s *Service) CurrentCombinedBase(ctx context.Context, row model.MerchantOrder, payer int64) (*CombinedBaseAttempt, error) {
	// Failure releases the order for a new payment. The last quote still
	// identifies the payer's receipt until the next reservation.
	if !row.BaseQuoteIdx.Valid || (!row.CombinedBaseId.Valid && (row.State == OrderPaid || row.State == OrderProcessing)) {
		return nil, nil
	}
	a, err := s.combinedBaseAttempt(ctx, payer, row.ShareToken, row.BaseQuoteIdx.String)
	if errors.Is(err, sqlx.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if a.State == combinedReleased || (a.Id != row.CombinedBaseId.Int64 && a.State != model.CombinedBaseFailed) {
		return nil, nil
	}
	return &a, nil
}

// Serializes reserve, cancellation and admission on the payer, order and then
// attempt. No chain calls occur under these locks.
func (s *Service) changeCombinedBase(ctx context.Context, actor user.Actor, token string, a CombinedBaseAttempt, signature string) (model.MerchantOrder, error) {
	accept := signature != ""
	var row model.MerchantOrder
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		u, err := s.users.CheckActorInSession(ctx, tx, actor)
		if err != nil {
			return err
		}
		conn := sqlx.NewSqlConnFromSession(tx)
		var active bool
		row, active, err = lockOrderForPayment(ctx, conn, a.OrderId, token)
		if err != nil {
			return err
		}
		terms := a.SnapshotJson
		if err = tx.QueryRowCtx(ctx, &a.MerchantCombinedBaseQuote, "SELECT * FROM merchant_combined_base_quote WHERE id=? FOR UPDATE", a.Id); err != nil {
			return err
		}
		q := a.Quote
		if !accept && a.State != combinedOffered || accept && combinedBaseAdmitted(a.State) {
			return nil
		}
		if a.SnapshotJson != terms || !active || !s.localPaymentsEnabled || row.AmountUsd.Sub(a.BalanceUsd).StringFixed(2) != q.TargetUSD || row.Id != a.OrderId || a.PayerId != u.Id || a.QuoteIdx != q.QuoteIdx {
			return apperror.New(apperror.Conflict, nil)
		}
		if accept {
			if a.State != combinedReserved || row.State != OrderProcessing || row.CombinedBaseId.Int64 != a.Id || row.BaseQuoteIdx.String != q.QuoteIdx {
				return apperror.New(apperror.Conflict, nil)
			}
		} else if !s.canSplitOrder(row) || row.CombinedBaseId.Valid || row.CombinedAttemptId.Valid {
			return apperror.New(apperror.Conflict, nil)
		}
		policy, now, err := transfer.ReadPolicy(ctx, conn, u)
		if err != nil {
			return err
		}
		if !now.Before(a.ExpiresAt) || !now.Before(row.ExpiresAt) {
			return apperror.New(apperror.Conflict, nil)
		}
		// The reservation already counts the whole order on its UTC day.
		if accept && !a.ReservedAt.Time.Before(policy.ResetAt.AddDate(0, 0, -1)) {
			policy.Remaining = policy.Plan.DailyOutgoingLimit.Sub(policy.Used.Sub(row.AmountUsd))
		}
		if err = policy.CheckMerchantPayment(row.AmountUsd); err != nil {
			return err
		}
		now = now.Truncate(time.Millisecond)
		if accept {
			return admitCombinedBase(ctx, tx, a, now, signature)
		}
		return s.reserveCombinedBase(ctx, tx, a, now)
	})
	if errors.Is(err, account.ErrInsufficientBalance) {
		err = apperror.New(apperror.InsufficientBalance, err)
	}
	if err != nil {
		return row, err
	}
	return s.Checkout(ctx, token)
}

func admitCombinedBase(ctx context.Context, tx sqlx.Session, a CombinedBaseAttempt, now time.Time, signature string) error {
	q := a.Quote
	_, err := dm.NewBaseDepositOrderModel(sqlx.NewSqlConnFromSession(tx)).Insert(ctx, &dm.BaseDepositOrder{QuoteIdx: q.QuoteIdx, AssetId: q.AssetID, UserSignature: signature, State: deposit.Accepted, Sponsor: strings.ToLower(q.FeePayer), AcceptedAt: now})
	if err != nil {
		return err
	}
	if _, err = tx.ExecCtx(ctx, "UPDATE merchant_base_payment SET accepted_at=? WHERE quote_idx=?", now, q.QuoteIdx); err != nil {
		return err
	}
	return combinedOneRow(tx.ExecCtx(ctx, "UPDATE merchant_combined_base_quote SET state=? WHERE id=? AND state=? AND expires_at>UTC_TIMESTAMP(3)", model.CombinedBaseAccepted, a.Id, combinedReserved))
}

func (s *Service) reserveCombinedBase(ctx context.Context, tx sqlx.Session, a CombinedBaseAttempt, now time.Time) error {
	q := a.Quote
	hold, err := s.accounts.Hold(ctx, tx, account.HoldRequest{UserID: a.PayerId, BusinessType: account.BusinessCombinedBasePrincipal, BusinessID: a.Id, Amount: a.BalanceUsd})
	if err != nil {
		return err
	}
	if _, err = tx.ExecCtx(ctx, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,?,?,?,?)", q.QuoteIdx, a.PayerId, a.SnapshotJson, a.ExpiresAt, now); err != nil {
		return err
	}
	if _, err = tx.ExecCtx(ctx, "INSERT INTO merchant_base_payment(quote_idx,order_id,payer_id,accepted_at) VALUES(?,?,?,?)", q.QuoteIdx, a.OrderId, a.PayerId, now); err != nil {
		return err
	}
	if err = deposit.ReserveMerchantBaseGas(ctx, tx, s.accounts, a.PayerId, q); err != nil {
		return err
	}
	if err = combinedOneRow(tx.ExecCtx(ctx, "UPDATE merchant_combined_base_quote SET state=?,reserved_at=?,principal_hold_id=? WHERE id=? AND state=? AND expires_at>UTC_TIMESTAMP(3)", combinedReserved, now, hold, a.Id, combinedOffered)); err != nil {
		return err
	}
	return combinedOneRow(tx.ExecCtx(ctx, `UPDATE merchant_order SET state=?,combined_base_id=?,base_quote_idx=?,sol_quote_idx=NULL,ton_quote_idx=NULL,sol_payer_id=NULL,sol_accepted_at=NULL
			WHERE id=? AND state=? AND expires_at>UTC_TIMESTAMP(3)`, OrderProcessing, a.Id, q.QuoteIdx, a.OrderId, OrderOpen))
}

func (s *Service) ReserveCombinedBase(ctx context.Context, chain *chainassets.Service, actor user.Actor, asset, token, idx, balance string, caps chainassets.BaseGasConsent) (model.MerchantOrder, error) {
	var row model.MerchantOrder
	a, err := s.combinedBaseForAsset(ctx, actor.UserID, asset, token, idx)
	if err != nil {
		return row, err
	}
	if balance != a.Quote.CombinedBalanceUSD || caps.PaymentUSD != a.Quote.BasePaymentCapUSD || caps.ChangeUSD != a.Quote.BaseChangeCapUSD {
		return row, apperror.New(apperror.Conflict, nil)
	}
	if a.State != combinedOffered {
		return s.Checkout(ctx, token)
	}
	if !s.localPaymentsEnabled || time.Now().UnixMilli() >= a.Quote.ExpiresAt {
		return row, apperror.New(apperror.Conflict, nil)
	}
	if err = chain.CheckCombinedBase(ctx, actor.UserID, a.Quote); err != nil {
		return row, err
	}
	return s.changeCombinedBase(ctx, actor, token, a, "")
}

func (s *Service) PrepareCombinedBase(ctx context.Context, chain *chainassets.Service, actor user.Actor, asset, token, idx string) (chainassets.DepositPreview, error) {
	a, err := s.combinedBaseForAsset(ctx, actor.UserID, asset, token, idx)
	if err != nil {
		return chainassets.DepositPreview{}, err
	}
	if !s.localPaymentsEnabled || !chain.SupportsMerchantBase(a.Quote.AssetID) || a.State != combinedReserved || time.Now().UnixMilli() >= a.Quote.ExpiresAt {
		return chainassets.DepositPreview{}, apperror.New(apperror.Conflict, nil)
	}
	return a.Quote, nil
}

func combinedBaseAdmitted(state string) bool {
	return state == model.CombinedBaseAccepted || state == model.CombinedBaseSettled || state == model.CombinedBaseFailed
}

func (s *Service) AuthorizeCombinedBase(ctx context.Context, chain *chainassets.Service, actor user.Actor, asset, token, idx, signature string, caps chainassets.BaseGasConsent) (model.MerchantOrder, error) {
	var row model.MerchantOrder
	a, err := s.combinedBaseForAsset(ctx, actor.UserID, asset, token, idx)
	if err != nil {
		return row, err
	}
	q := a.Quote
	if caps.PaymentUSD != q.BasePaymentCapUSD || caps.ChangeUSD != q.BaseChangeCapUSD {
		return row, apperror.New(apperror.Conflict, nil)
	}
	if len(signature) != 132 {
		return row, apperror.New(apperror.InvalidArgument, nil)
	}
	auth, err := q.BaseAuthorization()
	if err != nil {
		return row, err
	}
	signature = strings.ToLower(signature)
	data, err := auth.Data(signature)
	if err != nil {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	if combinedBaseAdmitted(a.State) {
		return s.Checkout(ctx, token)
	}
	if !s.localPaymentsEnabled || !chain.SupportsMerchantBase(q.AssetID) || a.State != combinedReserved || time.Now().UnixMilli() >= q.ExpiresAt {
		return row, apperror.New(apperror.Conflict, nil)
	}
	if err = chain.AdmitBaseDeposit(ctx, actor.UserID, q, data); err != nil {
		return row, err
	}
	return s.changeCombinedBase(ctx, actor, token, a, signature)
}

func (s *Service) releaseCombinedBase(ctx context.Context, tx sqlx.Session, a model.MerchantCombinedBaseQuote, reason string) error {
	var row model.MerchantOrder
	if err := tx.QueryRowCtx(ctx, &row, orderSelect+" WHERE id=? FOR UPDATE", a.OrderId); err != nil {
		return err
	}
	if err := tx.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_combined_base_quote WHERE id=? FOR UPDATE", a.Id); err != nil {
		return err
	}
	if a.State == combinedReleased {
		return nil
	}
	if a.State != combinedReserved || row.State != OrderProcessing || row.CombinedBaseId.Int64 != a.Id || row.BaseQuoteIdx.String != a.QuoteIdx {
		return apperror.New(apperror.Conflict, nil)
	}
	var q chainassets.DepositPreview
	if err := json.Unmarshal([]byte(a.SnapshotJson), &q); err != nil {
		return err
	}
	if q.QuoteIdx != a.QuoteIdx {
		return errors.New("combined Base reservation mismatch")
	}
	if _, err := s.accounts.Release(ctx, tx, a.PrincipalHoldId.Int64, reason); err != nil {
		return err
	}
	if err := deposit.ReleaseUnsignedBaseGas(ctx, tx, s.accounts, q, reason); err != nil {
		return err
	}
	if err := combinedOneRow(tx.ExecCtx(ctx, "UPDATE merchant_base_payment SET settled_at=UTC_TIMESTAMP(3),charged_atoms='0',refund_atoms='0' WHERE quote_idx=? AND settled_at IS NULL AND broadcast_started_at IS NULL", a.QuoteIdx)); err != nil {
		return err
	}
	if err := combinedOneRow(tx.ExecCtx(ctx, "UPDATE merchant_combined_base_quote SET state=? WHERE id=?", combinedReleased, a.Id)); err != nil {
		return err
	}
	return combinedOneRow(tx.ExecCtx(ctx, "UPDATE merchant_order SET state=?,combined_base_id=NULL,base_quote_idx=NULL WHERE id=? AND combined_base_id=?", OrderOpen, row.Id, a.Id))
}

func (s *Service) ReleaseCombinedBase(ctx context.Context, actor user.Actor, asset, token, idx string) (model.MerchantOrder, error) {
	a, err := s.combinedBaseForAsset(ctx, actor.UserID, asset, token, idx)
	if err != nil {
		return model.MerchantOrder{}, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if _, err := s.users.CheckActorInSession(ctx, tx, actor); err != nil {
			return err
		}
		return s.releaseCombinedBase(ctx, tx, a.MerchantCombinedBaseQuote, am.HoldCancelled)
	})
	if err != nil {
		return model.MerchantOrder{}, err
	}
	return s.Checkout(ctx, token)
}

func (s *Service) ExpireUnsignedCombinedBase(ctx context.Context) (bool, error) {
	var a model.MerchantCombinedBaseQuote
	err := s.store.conn.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_combined_base_quote WHERE state=? AND expires_at<=UTC_TIMESTAMP(3) ORDER BY expires_at,id LIMIT 1", combinedReserved)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		return s.releaseCombinedBase(ctx, tx, a, am.HoldNotExecuted)
	})
	return err == nil, err
}
