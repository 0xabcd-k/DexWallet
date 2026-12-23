package backoffice

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	dm "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func combinedSignatureAccepted(state string) bool {
	return state == model.CombinedSolAccepted || state == model.CombinedSolSettled || state == model.CombinedSolFailed
}

// Use the terms already reserved, including for reservations created before signature support.
func (s *Service) combinedSigningTerms(ctx context.Context, actor user.Actor, token, idx, asset string) (r model.MerchantCombinedSolQuote, q chainassets.DepositPreview, err error) {
	r, q, err = s.combinedOffer(ctx, actor, token, idx, asset)
	if err != nil {
		return
	}
	order, err := s.Idx(OrderRealm, r.OrderId)
	if err != nil {
		return r, q, err
	}
	cap, err := q.SolFailureBudget()
	if err != nil {
		return r, q, err
	}
	if q.MerchantOrderIdx != order || q.Beneficiary != nil || q.QuoteIdx != idx || q.SolOrderIdx != idx || !r.FailureCapUsd.Equal(cap) || q.ExpiresAt != r.ExpiresAt.UnixMilli() {
		return r, q, errors.New("combined reservation and SOL terms disagree")
	}
	if asset != chainassets.SolanaDevnetSOL && q.SolBlockhashSlot <= 0 {
		return r, q, apperror.New(apperror.Conflict, errors.New("SPL reservation predates the signed payment window; cancel and quote again"))
	}
	q.CombinedBalanceUSD = r.BalanceUsd.StringFixed(2)
	q.SolFailureFeeCapUSD = cap.StringFixed(2)
	return
}

func (s *Service) PrepareCombinedSigning(ctx context.Context, actor user.Actor, token, idx, asset string) (chainassets.DepositPreview, error) {
	r, q, err := s.combinedSigningTerms(ctx, actor, token, idx, asset)
	if err != nil {
		return chainassets.DepositPreview{}, err
	}
	if !s.localPaymentsEnabled || r.State != combinedReserved || time.Now().UnixMilli() >= q.ExpiresAt {
		return chainassets.DepositPreview{}, apperror.New(apperror.Conflict, nil)
	}
	return q, nil
}

func (s *Service) AuthorizeCombinedSolana(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, idx, signature, consent, asset string) (model.MerchantOrder, error) {
	var row model.MerchantOrder
	if len(signature) > 88 || signature == "" {
		return row, apperror.New(apperror.InvalidArgument, nil)
	}
	r, q, err := s.combinedSigningTerms(ctx, actor, token, idx, asset)
	if err != nil {
		return row, err
	}
	if consent != q.SolFailureFeeCapUSD {
		return row, apperror.New(apperror.Conflict, errors.New("combined failure fee differs from reservation"))
	}
	payment, err := q.MerchantSolPayment()
	if err != nil {
		return row, err
	}
	msg, err := payment.Terms.Check(q, q.FeePayer, signature)
	if err != nil {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	// Replays only read the order. Rechecking the chain here would lose successful
	// admissions after a timeout, block expiry or an endpoint outage.
	if combinedSignatureAccepted(r.State) {
		return s.Checkout(ctx, token)
	}
	if r.State != combinedReserved || !s.localPaymentsEnabled || !chain.SupportsMerchantSol(q.AssetID) {
		return row, apperror.New(apperror.Conflict, nil)
	}
	sig, _ := base58.Decode(signature) // Verified against the original message above.
	if err = chain.CheckSolDeposit(ctx, actor.UserID, q, msg, sig); err != nil {
		return row, err
	}
	snapshot, err := json.Marshal(q)
	if err != nil {
		return row, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		u, err := s.users.CheckActorInSession(ctx, tx, actor)
		if err != nil {
			return err
		}
		conn := sqlx.NewSqlConnFromSession(tx)
		var active bool
		row, active, err = lockOrderForPayment(ctx, conn, r.OrderId, token)
		if err != nil {
			return err
		}
		if err = tx.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_combined_sol_quote WHERE id=? FOR UPDATE", r.Id); err != nil {
			return err
		}
		if combinedSignatureAccepted(r.State) {
			return nil
		}
		if !active || r.State != combinedReserved || row.State != OrderProcessing || row.CombinedAttemptId.Int64 != r.Id || row.SolPayerId.Int64 != u.Id || !row.SolAcceptedAt.Valid || row.AmountUsd.Sub(r.BalanceUsd).StringFixed(2) != q.TargetUSD {
			return apperror.New(apperror.Conflict, nil)
		}
		policy, now, err := transfer.ReadPolicy(ctx, conn, u)
		if err != nil {
			return err
		}
		if now.UnixMilli() >= q.ExpiresAt || !now.Before(row.ExpiresAt) {
			return apperror.New(apperror.Conflict, nil)
		}
		// ReadPolicy already counts this reservation for its UTC day. Re-evaluate the
		// current plan against the other spending before moving usage to acceptance day.
		if !row.SolAcceptedAt.Time.Before(policy.ResetAt.AddDate(0, 0, -1)) {
			policy.Remaining = policy.Plan.DailyOutgoingLimit.Sub(policy.Used.Sub(row.AmountUsd))
		}
		if err = policy.CheckMerchantPayment(row.AmountUsd); err != nil {
			return err
		}
		now = now.Truncate(time.Millisecond)
		if _, err = tx.ExecCtx(ctx, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,?,?,?,?)", idx, u.Id, string(snapshot), r.ExpiresAt, r.ReservedAt.Time); err != nil {
			return err
		}
		_, err = dm.NewSolDepositOrderModel(conn).Insert(ctx, &dm.SolDepositOrder{
			QuoteIdx: idx, OrderIdx: q.SolOrderIdx, AssetId: q.AssetID,
			MessageBase64: q.SolMessage, MessageSha256: q.MessageSHA256, LastValidHeight: q.SolLastValidHeight,
			ReviewAfter: time.UnixMilli(q.SolReviewAt).UTC(), UserSignature: signature,
			AcceptedAt: sql.NullTime{Time: now, Valid: true}, ExecutionState: deposit.SolWaiting,
			FailureFeeCapUsd: decimal.NullDecimal{Decimal: r.FailureCapUsd, Valid: true}, FailureFeeHoldId: r.FailureHoldId,
		})
		if err != nil {
			return err
		}
		if err = combinedOneRow(tx.ExecCtx(ctx, "UPDATE merchant_combined_sol_quote SET state=? WHERE id=? AND state=? AND expires_at>UTC_TIMESTAMP(3)", model.CombinedSolAccepted, r.Id, combinedReserved)); err != nil {
			return err
		}
		if err = combinedOneRow(tx.ExecCtx(ctx, "UPDATE merchant_order SET sol_quote_idx=?,sol_accepted_at=? WHERE id=? AND combined_attempt_id=? AND state=? AND expires_at>UTC_TIMESTAMP(3)", idx, now, row.Id, r.Id, OrderProcessing)); err != nil {
			return err
		}
		row.SolQuoteIdx = sql.NullString{String: idx, Valid: true}
		return nil
	})
	return row, err
}
