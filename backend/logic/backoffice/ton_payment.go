package backoffice

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	dm "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (s *Service) AuthorizeMerchantTON(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, idx, sig, proof string) (TONFeeState, error) {
	var state TONFeeState
	if !orderToken.MatchString(token) || !orderToken.MatchString(idx) || len(sig) != 128 || len(proof) != 128 {
		return state, apperror.New(apperror.InvalidArgument, nil)
	}
	order, err := s.Checkout(ctx, token)
	if err != nil {
		return state, err
	}
	var offer model.MerchantTonFeeQuote
	err = s.store.conn.QueryRowCtx(ctx, &offer, "SELECT * FROM merchant_ton_fee_quote WHERE quote_idx=? AND payer_id=? AND order_id=?", idx, actor.UserID, order.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return state, apperror.New(apperror.NotFound, nil)
	}
	if err != nil {
		return state, err
	}
	var terms chainassets.MerchantTONPreview
	if err = json.Unmarshal([]byte(offer.SnapshotJson), &terms); err != nil {
		return state, err
	}
	q := terms.Execution
	id, err := s.Idx(OrderRealm, order.Id)
	if err != nil {
		return state, err
	}
	if q == nil || q.AssetID != chainassets.TONTestnetNative || q.MerchantOrderIdx != id || q.QuoteIdx != idx || q.ExpiresAt != offer.ExpiresAt.UnixMilli() || q.TargetUSD != order.AmountUsd.StringFixed(2) || q.TONChangeCapUSD != terms.ChangeBudgetUSD || q.TONFailureFeeCapUSD != terms.FailureBudgetUSD {
		return state, apperror.New(apperror.Conflict, errors.New("merchant signature terms unavailable"))
	}
	cap, err := q.TONFailureBudget()
	if err != nil {
		return state, err
	}
	change, err := decimal.NewFromString(terms.ChangeBudgetUSD)
	if err != nil {
		return state, err
	}
	relay, err := q.BindTONDeposit(sig, proof)
	if err != nil {
		return state, apperror.New(apperror.InvalidArgument, err)
	}
	state = TONFeeState{deposit.Accepted, q.ExpiresAt}
	if offer.AcceptedAt.Valid {
		return state, nil
	}
	if !offer.ActiveSlot.Valid || time.Now().UnixMilli() >= q.ExpiresAt || !s.CanPreviewTON(order, chain) {
		return state, apperror.New(apperror.Conflict, nil)
	}
	if err = chain.AdmitTONDeposit(ctx, actor.UserID, *q, sig); err != nil {
		return state, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		u, err := s.users.CheckActorInSession(ctx, tx, actor)
		if err != nil {
			return err
		}
		conn := sqlx.NewSqlConnFromSession(tx)
		order, active, err := lockOrderForPayment(ctx, conn, order.Id, token)
		if err != nil {
			return err
		}
		var r model.MerchantTonFeeQuote
		if err = tx.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_ton_fee_quote WHERE id=? FOR UPDATE", offer.Id); err != nil {
			return err
		}
		if r.AcceptedAt.Valid {
			return nil
		}
		if !active || !s.CanPreviewTON(order, chain) || !r.ActiveSlot.Valid || r.ActiveSlot.Int64 != 1 || r.FailureHoldId.Valid != cap.IsPositive() || r.ChangeHoldId.Valid != change.IsPositive() {
			return apperror.New(apperror.Conflict, nil)
		}
		policy, now, err := transfer.ReadPolicy(ctx, conn, u)
		if err != nil {
			return err
		}
		if err = policy.CheckOutgoing(order.AmountUsd); err != nil {
			return err
		}
		now = now.Truncate(time.Millisecond)
		if !now.Before(r.ExpiresAt) || !now.Before(order.ExpiresAt) {
			return apperror.New(apperror.Conflict, nil)
		}
		q.FeeFundingPending = false
		snapshot, err := json.Marshal(q)
		if err != nil {
			return err
		}
		_, err = dm.NewDepositQuoteConfirmationModel(conn).Insert(ctx, &dm.DepositQuoteConfirmation{QuoteIdx: idx, UserId: u.Id, ConfirmedAt: r.ReservedAt.Time, QuoteExpiresAt: r.ExpiresAt, SnapshotJson: string(snapshot)})
		if err != nil {
			return err
		}
		_, err = dm.NewTonDepositOrderModel(conn).Insert(ctx, &dm.TonDepositOrder{QuoteIdx: idx, AuthHash: relay.AuthHash, UserSignature: strings.ToLower(sig), OrderSignature: strings.ToLower(proof), AcceptedAt: now, State: deposit.Accepted, FailureFeeCapUsd: decimal.NewNullDecimal(cap), FailureFeeHoldId: r.FailureHoldId})
		if err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE merchant_ton_fee_quote SET active_slot=NULL,accepted_at=? WHERE id=?", now, r.Id)
		if err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE merchant_order SET state=?,ton_quote_idx=?,base_quote_idx=NULL,sol_quote_idx=NULL,sol_payer_id=NULL,sol_accepted_at=NULL WHERE id=?", OrderProcessing, idx, order.Id)
		return err
	})
	return state, err
}
