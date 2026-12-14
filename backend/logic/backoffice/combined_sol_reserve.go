package backoffice

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	combinedOffered  = "offered"
	combinedReserved = "reserved_unsigned"
	combinedReleased = "released"
)

type CombinedSolReservation struct {
	QuoteIdx, State, BalanceUSD, FailureCapUSD, AssetID, Total, Wallet, SigningMessageSHA256 string
	ExpiresAt                                                                                int64
}

func combinedOneRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return apperror.New(apperror.Conflict, errors.New("combined payment changed or expired"))
	}
	return err
}

func reservationView(r model.MerchantCombinedSolQuote, q chainassets.DepositPreview) CombinedSolReservation {
	return CombinedSolReservation{QuoteIdx: r.QuoteIdx, State: r.State, BalanceUSD: r.BalanceUsd.StringFixed(2), FailureCapUSD: r.FailureCapUsd.StringFixed(2), AssetID: q.AssetID, Total: q.PayQuantity, Wallet: q.WalletAddress, ExpiresAt: r.ExpiresAt.UnixMilli()}
}

// Both checkout and an idempotent confirmation can recover the payer's original attempt.
func (s *Service) CurrentCombinedSol(ctx context.Context, order model.MerchantOrder, payer int64) (*CombinedSolReservation, error) {
	if !order.CombinedAttemptId.Valid || order.SolPayerId.Int64 != payer {
		return nil, nil
	}
	var r model.MerchantCombinedSolQuote
	err := s.store.conn.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_combined_sol_quote WHERE id=? AND payer_id=? AND order_id=? AND state IN (?,?,?)", order.CombinedAttemptId.Int64, payer, order.Id, combinedReserved, model.CombinedSolAccepted, model.CombinedSolSettled)
	if errors.Is(err, sqlx.ErrNotFound) {
		return nil, nil
	} // A cancellation may have committed since checkout read the order.
	if err != nil {
		return nil, err
	}
	var q chainassets.DepositPreview
	if err = json.Unmarshal([]byte(r.SnapshotJson), &q); err != nil {
		return nil, err
	}
	view := reservationView(r, q)
	if s.localPaymentsEnabled && r.State == combinedReserved && q.AssetID == chainassets.SolanaDevnetUSDC && q.SolBlockhashSlot > 0 {
		view.SigningMessageSHA256 = q.MessageSHA256
	}
	return &view, nil
}

func (s *Service) combinedOffer(ctx context.Context, actor user.Actor, token, idx, asset string) (r model.MerchantCombinedSolQuote, q chainassets.DepositPreview, err error) {
	if !orderToken.MatchString(token) || !orderToken.MatchString(idx) {
		return r, q, apperror.New(apperror.InvalidArgument, nil)
	}
	err = s.store.conn.QueryRowCtx(ctx, &r, `SELECT q.* FROM merchant_combined_sol_quote q JOIN merchant_order o ON o.id=q.order_id
		WHERE o.share_token=? AND q.quote_idx=? AND q.payer_id=?`, token, idx, actor.UserID)
	if errors.Is(err, sqlx.ErrNotFound) {
		return r, q, apperror.New(apperror.NotFound, err)
	}
	if err == nil {
		err = json.Unmarshal([]byte(r.SnapshotJson), &q)
		if err == nil && q.AssetID != asset {
			err = apperror.New(apperror.Conflict, errors.New("combined quote belongs to a different payment asset"))
		}
	}
	return
}

func (s *Service) ReserveCombinedSolana(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, idx, balance, failureCap, asset string) (state CombinedSolReservation, err error) {
	r, q, err := s.combinedOffer(ctx, actor, token, idx, asset)
	if err != nil {
		return state, err
	}
	if r.BalanceUsd.StringFixed(2) != balance || r.FailureCapUsd.StringFixed(2) != failureCap {
		return state, apperror.New(apperror.Conflict, errors.New("combined consent differs from quoted funds"))
	}
	if r.State != combinedOffered {
		return reservationView(r, q), nil
	}
	if !chain.SupportsMerchantSol(asset) || !s.localPaymentsEnabled {
		return state, apperror.New(apperror.Unprocessable, nil)
	}
	msg, err := base64.StdEncoding.DecodeString(q.SolMessage)
	if err != nil {
		return state, err
	}
	// Recheck the original block, exact fee and executable wallet balance before taking SQL locks.
	if err = chain.CheckSolDeposit(ctx, actor.UserID, q, msg, nil); err != nil {
		return state, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		u, err := s.users.CheckActorInSession(ctx, tx, actor)
		if err != nil {
			return err
		}
		conn := sqlx.NewSqlConnFromSession(tx)
		order, active, err := lockOrderForPayment(ctx, conn, r.OrderId, token)
		if err != nil {
			return err
		}
		if err = tx.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_combined_sol_quote WHERE id=? FOR UPDATE", r.Id); err != nil {
			return err
		}
		if r.State != combinedOffered {
			return nil
		}
		if !active || !s.CanPreviewCombinedSol(order, chain, asset) || order.CombinedAttemptId.Valid {
			return apperror.New(apperror.Conflict, nil)
		}
		policy, now, err := transfer.ReadPolicy(ctx, conn, u)
		if err != nil {
			return err
		}
		if !now.Before(r.ExpiresAt) || order.AmountUsd.Sub(r.BalanceUsd).StringFixed(2) != q.TargetUSD {
			return apperror.New(apperror.Conflict, nil)
		}
		if err = policy.CheckOutgoing(order.AmountUsd); err != nil {
			return err
		}
		principal, err := s.accounts.Hold(ctx, tx, account.HoldRequest{UserID: u.Id, BusinessType: account.BusinessCombinedSolPrincipal, BusinessID: r.Id, Amount: r.BalanceUsd})
		if err != nil {
			return err
		}
		var failure sql.NullInt64
		if r.FailureCapUsd.IsPositive() {
			id, err := s.accounts.Hold(ctx, tx, account.HoldRequest{UserID: u.Id, BusinessType: account.BusinessCombinedSolFailure, BusinessID: r.Id, Amount: r.FailureCapUsd})
			if err != nil {
				return err
			}
			failure = sql.NullInt64{Int64: id, Valid: true}
		}
		// The late-payment watcher currently tracks native SOL transfers.
		if asset == chainassets.SolanaDevnetSOL {
			if _, err = tx.ExecCtx(ctx, `INSERT INTO merchant_combined_sol_collector(owner,first_reserved_at) VALUES(?,UTC_TIMESTAMP(3))
            ON DUPLICATE KEY UPDATE owner=merchant_combined_sol_collector.owner`, q.Recipient); err != nil {
				return err
			}
		}
		err = combinedOneRow(tx.ExecCtx(ctx, `UPDATE merchant_combined_sol_quote SET state=?,reserved_at=UTC_TIMESTAMP(3),principal_hold_id=?,failure_hold_id=?
			WHERE id=? AND state=? AND expires_at>UTC_TIMESTAMP(3)`, combinedReserved, principal, failure, r.Id, combinedOffered))
		if err != nil {
			return err
		}
		// The existing SOL payer/day fields count the whole order against the shared outgoing limit.
		err = combinedOneRow(tx.ExecCtx(ctx, `UPDATE merchant_order SET state=?,combined_attempt_id=?,sol_payer_id=?,sol_accepted_at=?,sol_quote_idx=NULL,ton_quote_idx=NULL,base_quote_idx=NULL
			WHERE id=? AND state=? AND expires_at>UTC_TIMESTAMP(3) AND combined_attempt_id IS NULL`, OrderProcessing, r.Id, u.Id, now, order.Id, OrderOpen))
		if err == nil {
			r.State = combinedReserved
		}
		return err
	})
	if errors.Is(err, account.ErrInsufficientBalance) {
		return state, apperror.New(apperror.InsufficientBalance, err)
	}
	return reservationView(r, q), err
}

func (s *Service) ReleaseCombinedSolana(ctx context.Context, actor user.Actor, token, idx, asset string) (state CombinedSolReservation, err error) {
	r, q, err := s.combinedOffer(ctx, actor, token, idx, asset)
	if err != nil {
		return state, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if _, err := s.users.CheckActorInSession(ctx, tx, actor); err != nil {
			return err
		}
		return s.releaseUnsignedCombined(ctx, tx, &r, am.HoldCancelled)
	})
	return reservationView(r, q), err
}

func (s *Service) releaseUnsignedCombined(ctx context.Context, tx sqlx.Session, r *model.MerchantCombinedSolQuote, reason string) error {
	var order model.MerchantOrder
	if err := tx.QueryRowCtx(ctx, &order, orderSelect+" WHERE id=? FOR UPDATE", r.OrderId); err != nil {
		return err
	}
	if err := tx.QueryRowCtx(ctx, r, "SELECT * FROM merchant_combined_sol_quote WHERE id=? FOR UPDATE", r.Id); err != nil {
		return err
	}
	if r.State == combinedReleased {
		return nil
	}
	if r.State != combinedReserved || order.CombinedAttemptId.Int64 != r.Id || order.State != OrderProcessing {
		return apperror.New(apperror.Conflict, nil)
	}
	for _, hold := range []sql.NullInt64{r.PrincipalHoldId, r.FailureHoldId} {
		if hold.Valid {
			if _, err := s.accounts.Release(ctx, tx, hold.Int64, reason); err != nil {
				return err
			}
		}
	}
	if err := combinedOneRow(tx.ExecCtx(ctx, "UPDATE merchant_combined_sol_quote SET state=?,released_at=UTC_TIMESTAMP(3) WHERE id=? AND state=?", combinedReleased, r.Id, combinedReserved)); err != nil {
		return err
	}
	err := combinedOneRow(tx.ExecCtx(ctx, "UPDATE merchant_order SET state=?,combined_attempt_id=NULL,sol_payer_id=NULL,sol_accepted_at=NULL WHERE id=? AND combined_attempt_id=?", OrderOpen, order.Id, r.Id))
	if err == nil {
		r.State = combinedReleased
	}
	return err
}

// No platform signature can exist before acceptance commits an execution row.
// Cancellation removes admission for any user-only signature still in flight.
func (s *Service) ExpireUnsignedCombinedSol(ctx context.Context) (bool, error) {
	var r model.MerchantCombinedSolQuote
	err := s.store.conn.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_combined_sol_quote WHERE state=? AND expires_at<=UTC_TIMESTAMP(3) ORDER BY expires_at,id LIMIT 1", combinedReserved)
	if errors.Is(err, sqlx.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		return s.releaseUnsignedCombined(ctx, tx, &r, am.HoldNotExecuted)
	})
	return err == nil, err
}
