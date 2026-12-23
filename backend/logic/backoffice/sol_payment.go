package backoffice

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	dm "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const OrderProcessing = model.OrderProcessing

func (s *Service) CanQuoteSol(row model.MerchantOrder, chain *chainassets.Service, asset string) bool {
	return s.localPaymentsEnabled && chain.SupportsMerchantSol(asset) && row.State == OrderOpen && slices.Contains(strings.Split(row.Methods, ","), OrderChain)
}

func (s *Service) QuoteSol(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, wallet, asset string, supportsReserve bool) (chainassets.DepositPreview, error) {
	if chainassets.IsBaseWithdrawalAsset(asset) {
		return chainassets.DepositPreview{}, apperror.New(apperror.Unprocessable, nil)
	}
	return s.quoteMerchantChain(ctx, chain, actor, token, wallet, asset, supportsReserve)
}

func (s *Service) QuoteBaseETH(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, wallet string, includeChangeGas bool) (chainassets.DepositPreview, error) {
	return s.quoteMerchantChain(ctx, chain, actor, token, wallet, chainassets.BaseSepoliaETH, includeChangeGas)
}
func (s *Service) QuoteBaseUSDC(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, wallet string, includeChangeGas bool) (chainassets.DepositPreview, error) {
	return s.quoteMerchantChain(ctx, chain, actor, token, wallet, baseusdc.AssetID, includeChangeGas)
}

func (s *Service) CanQuoteBase(row model.MerchantOrder, chain *chainassets.Service, asset string) bool {
	return s.localPaymentsEnabled && chain.SupportsMerchantBase(asset) && row.State == OrderOpen && slices.Contains(strings.Split(row.Methods, ","), OrderChain)
}

func (s *Service) canQuoteMerchantChain(row model.MerchantOrder, chain *chainassets.Service, asset string) bool {
	if chainassets.IsBaseWithdrawalAsset(asset) {
		return s.CanQuoteBase(row, chain, asset)
	}
	return s.CanQuoteSol(row, chain, asset)
}

func (s *Service) checkMerchantQuotePayer(ctx context.Context, row model.MerchantOrder, actor user.Actor) error {
	active, err := s.merchantAcceptsPayments(ctx, row.MerchantId)
	if err != nil {
		return err
	}
	if !active {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	// Give the payer a usable confirmation screen. Admission rechecks the same
	// budget under the payer lock because another payment can win meanwhile.
	u, err := s.users.FindUserByID(ctx, actor.UserID)
	if err != nil {
		return err
	}
	policy, _, err := transfer.ReadPolicy(ctx, s.store.conn, u)
	if err != nil {
		return err
	}
	return policy.CheckMerchantPayment(row.AmountUsd)
}

func (s *Service) quoteMerchantChain(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, wallet, asset string, includeFeeTerms bool) (chainassets.DepositPreview, error) {
	var empty chainassets.DepositPreview
	row, err := s.Checkout(ctx, token)
	if err != nil {
		return empty, err
	}
	if !s.canQuoteMerchantChain(row, chain, asset) {
		return empty, apperror.New(apperror.Unprocessable, nil)
	}
	if err := s.checkMerchantQuotePayer(ctx, row, actor); err != nil {
		return empty, err
	}
	idx, err := s.Idx(OrderRealm, row.Id)
	if err != nil {
		return empty, err
	}
	var q chainassets.DepositPreview
	if chainassets.IsBaseWithdrawalAsset(asset) {
		q, err = chain.PreviewMerchantBase(ctx, actor.UserID, asset, idx, row.AmountUsd.StringFixed(2), wallet, includeFeeTerms)
	} else {
		q, err = chain.PreviewMerchantSol(ctx, actor.UserID, asset, idx, row.AmountUsd.StringFixed(2), wallet)
	}
	if err != nil {
		return empty, err
	}
	q.ExpiresAt = min(q.ExpiresAt, row.ExpiresAt.UnixMilli())
	if !chainassets.IsBaseWithdrawalAsset(asset) {
		message, err := base64.StdEncoding.DecodeString(q.SolMessage)
		if err != nil {
			return empty, err
		}
		if err = chain.CheckSolDeposit(ctx, actor.UserID, q, message, nil); err != nil {
			return empty, err
		}
	}
	if includeFeeTerms && q.BaseChangeGas != nil {
		budgets, err := q.BaseGasBudgets()
		if err != nil {
			return empty, err
		}
		q.BasePaymentCapUSD, q.BaseChangeCapUSD = budgets.PaymentUSD.StringFixed(2), budgets.ChangeUSD.StringFixed(2)
		total := budgets.PaymentUSD.Add(budgets.ChangeUSD)
		if total.IsPositive() {
			if err = s.accounts.CheckAvailableUSD(ctx, actor.UserID, total); err != nil {
				var app *apperror.Error
				if !errors.As(err, &app) || app.Code != apperror.InsufficientBalance {
					return empty, err
				}
				q.FeeFundingPending = true
			}
		}
	}
	if includeFeeTerms && q.SolOrderIdx != "" {
		if err := deposit.OfferSolGasReserve(ctx, s.accounts, actor.UserID, &q); err != nil {
			return empty, err
		}
	}
	if q.FeeFundingPending || q.HasUnfundedSponsoredFees() {
		q.FeeFundingPending = true
		return q, nil // No durable authorization can be created from this estimate.
	}
	snapshot, err := json.Marshal(q)
	if err != nil {
		return empty, err
	}
	res, err := s.store.conn.ExecCtx(ctx, `INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at)
 SELECT ?,?,?,? FROM DUAL WHERE UTC_TIMESTAMP(3) < ?`, q.QuoteIdx, actor.UserID, string(snapshot), time.UnixMilli(q.ExpiresAt).UTC(), time.UnixMilli(q.ExpiresAt).UTC())
	if err != nil {
		return empty, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return empty, err
	}
	if n != 1 {
		return empty, apperror.New(apperror.Conflict, nil)
	}
	return q, nil
}

func (s *Service) AuthorizeSol(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, quoteIdx, signature, consent string) (row model.MerchantOrder, err error) {
	return s.authorizeMerchantChain(ctx, chain, actor, token, quoteIdx, signature, "", consent, chainassets.BaseGasConsent{})
}

func (s *Service) AuthorizeBaseETH(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, quoteIdx, signature string, grant chainassets.BaseGasConsent) (model.MerchantOrder, error) {
	return s.authorizeMerchantChain(ctx, chain, actor, token, quoteIdx, strings.ToLower(signature), chainassets.BaseSepoliaETH, "", grant)
}
func (s *Service) AuthorizeBaseUSDC(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, quoteIdx, signature string, grant chainassets.BaseGasConsent) (model.MerchantOrder, error) {
	return s.authorizeMerchantChain(ctx, chain, actor, token, quoteIdx, strings.ToLower(signature), baseusdc.AssetID, "", grant)
}

func (s *Service) authorizeMerchantChain(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, quoteIdx, signature, baseAsset, consent string, grant chainassets.BaseGasConsent) (row model.MerchantOrder, err error) {
	base := baseAsset != ""
	if !orderToken.MatchString(quoteIdx) || !orderToken.MatchString(token) || (base && len(signature) != 132) || (!base && len(signature) > 88) {
		return row, apperror.New(apperror.InvalidArgument, nil)
	}
	rec, err := dm.NewDepositQuoteConfirmationModel(s.store.conn).FindOne(ctx, quoteIdx)
	if errors.Is(err, sql.ErrNoRows) || err == nil && rec.UserId != actor.UserID {
		return row, apperror.New(apperror.NotFound, nil)
	}
	if err != nil {
		return row, err
	}
	var q chainassets.DepositPreview
	if err = json.Unmarshal([]byte(rec.SnapshotJson), &q); err != nil {
		return row, err
	}
	if q.CombinedBalanceUSD != "" || q.FeeFundingPending || q.MerchantOrderIdx == "" || q.QuoteIdx != quoteIdx {
		return row, apperror.New(apperror.NotFound, nil)
	}
	if (!base && consent != q.SolFailureFeeCapUSD) || (base && (grant.PaymentUSD != q.BasePaymentCapUSD || grant.ChangeUSD != q.BaseChangeCapUSD)) {
		return row, apperror.New(apperror.Conflict, errors.New("fee authorization differs"))
	}
	id, err := s.Decode(OrderRealm, q.MerchantOrderIdx)
	if err != nil {
		return row, err
	}
	var msg []byte
	if base {
		auth, e := q.BaseAuthorization()
		if e != nil || q.AssetID != baseAsset {
			return row, apperror.New(apperror.InvalidArgument, e)
		}
		msg, err = auth.Data(signature)
	} else {
		payment, e := q.MerchantSolPayment()
		if e != nil {
			return row, e
		}
		msg, err = payment.Terms.Check(q, q.FeePayer, signature)
	}
	if err != nil {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	reserved := func(row model.MerchantOrder) bool {
		if base {
			return row.BaseQuoteIdx.String == quoteIdx
		}
		return row.SolQuoteIdx.String == quoteIdx
	}
	row, err = s.Checkout(ctx, token)
	if err != nil {
		return row, err
	}
	if row.Id != id {
		return row, apperror.New(apperror.Conflict, nil)
	}
	if reserved(row) {
		return row, nil
	}
	if (base && q.HasUnfundedSponsoredFees()) || !s.canQuoteMerchantChain(row, chain, q.AssetID) {
		return row, apperror.New(apperror.Conflict, nil)
	}
	if base {
		err = chain.AdmitBaseDeposit(ctx, actor.UserID, q, msg)
	} else {
		sig, _ := base58.Decode(signature)
		err = chain.CheckSolDeposit(ctx, actor.UserID, q, msg, sig)
	}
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
		row, active, err = lockOrderForPayment(ctx, conn, id, token)
		if err != nil {
			return err
		}
		if reserved(row) {
			return nil
		}
		if !active {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		if !s.canQuoteMerchantChain(row, chain, q.AssetID) || row.AmountUsd.StringFixed(2) != q.TargetUSD {
			return apperror.New(apperror.Conflict, nil)
		}
		policy, now, err := transfer.ReadPolicy(ctx, conn, u)
		if err != nil {
			return err
		}
		if now.UnixMilli() >= q.ExpiresAt || now.Before(rec.ConfirmedAt) || !now.Before(row.ExpiresAt) {
			return apperror.New(apperror.Conflict, nil)
		}
		if err = policy.CheckMerchantPayment(row.AmountUsd); err != nil {
			return err
		}
		accepted := sql.NullTime{Time: now.Truncate(time.Millisecond), Valid: true}
		if base {
			if err = reserveMerchantBase(ctx, conn, &row, u.Id, q, signature, accepted.Time); err != nil {
				return err
			}
			return deposit.ReserveMerchantBaseGas(ctx, tx, s.accounts, u.Id, q)
		}
		res, err := dm.NewSolDepositOrderModel(conn).Insert(ctx, &dm.SolDepositOrder{QuoteIdx: quoteIdx, OrderIdx: q.SolOrderIdx, AssetId: q.AssetID, MessageBase64: q.SolMessage, MessageSha256: q.MessageSHA256, LastValidHeight: q.SolLastValidHeight, ReviewAfter: time.UnixMilli(q.SolReviewAt).UTC(), AcceptedAt: accepted, UserSignature: signature, ExecutionState: deposit.SolWaiting})
		if err != nil {
			return err
		}
		oid, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if err = deposit.ReserveSolGas(ctx, tx, s.accounts, u.Id, oid, q, consent); err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE merchant_order SET state=?,ton_quote_idx=NULL,base_quote_idx=NULL,sol_quote_idx=?,sol_payer_id=?,sol_accepted_at=? WHERE id=?", OrderProcessing, quoteIdx, u.Id, accepted, id)
		if err == nil {
			row.BaseQuoteIdx = sql.NullString{}
			row.TonQuoteIdx = sql.NullString{}
			row.State = OrderProcessing
			row.SolQuoteIdx = sql.NullString{String: quoteIdx, Valid: true}
			row.SolPayerId = sql.NullInt64{Int64: u.Id, Valid: true}
			row.SolAcceptedAt = accepted
		}
		return err
	})
	return row, err
}
