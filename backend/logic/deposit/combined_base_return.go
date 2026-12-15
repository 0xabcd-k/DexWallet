package deposit

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	BaseReturnCumulative = "cumulative_v1"
	baseReturnPrefix     = chainsend.MerchantChangePrefix + "return-"
)

type BaseReturns struct {
	conn   sqlx.SqlConn
	db     *transaction.Runner
	ledger *account.Service
}

func NewBaseReturns(conn sqlx.SqlConn, db *transaction.Runner, ledger *account.Service) *BaseReturns {
	return &BaseReturns{conn, db, ledger}
}

type BaseReturn struct {
	bm.MerchantCombinedBaseReturn
	Hash      string `db:"incoming_hash"`
	AssetID   string `db:"asset_id"`
	From      string `db:"source_owner"`
	Collector string `db:"recipient_owner"`
	Amount    string `db:"amount_atoms"`
	Payer     int64  `db:"payer_id"`
}
type BaseReturnAttempt struct {
	Hash     string `db:"tx_hash"`
	State    string `db:"state"`
	Recovery string `db:"recovery_state"`
	Cost     string `db:"fee"`
	Decision string `db:"merchant_cost_decision"`
}

const returnSelect = `SELECT r.*,t.signature AS incoming_hash,e.source_owner,e.recipient_owner,e.asset_id,e.amount_atoms,c.payer_id
 FROM merchant_combined_base_return r JOIN chain_transfer_event e ON e.id=r.event_id
 JOIN chain_observed_transaction t ON t.id=e.transaction_id JOIN merchant_combined_base_quote c ON c.id=r.attempt_id
 JOIN merchant_order m ON m.id=c.order_id `

func (r BaseReturn) keyPrefix() string  { return fmt.Sprintf("%s%d:", baseReturnPrefix, r.Id) }
func (r BaseReturn) key(n int64) string { return fmt.Sprintf("%s%d", r.keyPrefix(), n) }
func (s *BaseReturns) Attempts(ctx context.Context, r BaseReturn) ([]BaseReturnAttempt, error) {
	rows := []BaseReturnAttempt{}
	if !r.PayoutId.Valid {
		return rows, nil
	}
	prefix := r.keyPrefix()
	err := s.conn.QueryRowsCtx(ctx, &rows, `SELECT tx_hash,state,recovery_state,COALESCE(merchant_return_fee_wei,'') AS fee,merchant_cost_decision FROM base_payout WHERE request_key LIKE CONCAT(?,'%') AND id<=? ORDER BY id`, prefix, r.PayoutId.Int64)
	if err == nil && len(rows) != int(r.PayoutAttempt)+1 {
		return nil, errors.New("missing Base refund history")
	}
	return rows, err
}
func (s *BaseReturns) List(ctx context.Context, payer int64, share string) ([]BaseReturn, error) {
	var rows []BaseReturn
	if payer <= 0 || !idxSyntax.MatchString(share) {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	err := s.conn.QueryRowsCtx(ctx, &rows, returnSelect+" WHERE c.payer_id=? AND m.share_token=? AND r.eligibility=? ORDER BY r.id DESC", payer, share, bm.CombinedReturnVerified)
	return rows, err
}
func findReturn(ctx context.Context, db sqlx.SqlConn, hash string, payer int64, share string, lock bool) (BaseReturn, error) {
	var r BaseReturn
	query := returnSelect + " WHERE t.network=? AND t.signature=?"
	args := []any{chainassets.BaseSepolia, strings.ToLower(hash)}
	if payer != 0 || share != "" {
		if payer <= 0 || !idxSyntax.MatchString(share) {
			return r, apperror.New(apperror.InvalidArgument, nil)
		}
		query += " AND c.payer_id=? AND m.share_token=? AND r.eligibility=?"
		args = append(args, payer, share, bm.CombinedReturnVerified)
	}
	if lock {
		query += " FOR UPDATE"
	}
	err := db.QueryRowCtx(ctx, &r, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return r, apperror.New(apperror.NotFound, err)
	}
	return r, err
}
func (s *BaseReturns) Find(ctx context.Context, hash string) (BaseReturn, error) {
	return findReturn(ctx, s.conn, hash, 0, "", false)
}
func returnConflict(reason string) error { return apperror.New(apperror.Conflict, errors.New(reason)) }

func (s *BaseReturns) Review(ctx context.Context, hash, fault, operator, reason string) error {
	operator, reason = strings.TrimSpace(operator), strings.TrimSpace(reason)
	if (fault != bm.CombinedReturnPayer && fault != bm.CombinedReturnPlatform) || operator == "" || reason == "" || utf8.RuneCountInString(operator) > 96 || utf8.RuneCountInString(reason) > 512 {
		return errors.New("responsibility, operator and supporting evidence required")
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		r, err := findReturn(ctx, sqlx.NewSqlConnFromSession(tx), hash, 0, "", true)
		if err != nil {
			return err
		}
		if r.Eligibility != bm.CombinedReturnVerified {
			return returnConflict("independent Base receipt not verified")
		}
		if r.ReviewedAt.Valid {
			if r.Responsibility == fault && r.ReviewedBy == operator && r.ReviewReason == reason {
				return nil
			}
			return returnConflict("different return decision")
		}
		_, err = tx.ExecCtx(ctx, "UPDATE merchant_combined_base_return SET responsibility=?,reviewed_by=?,review_reason=?,reviewed_at=UTC_TIMESTAMP(3) WHERE id=?", fault, operator, reason, r.Id)
		return err
	})
}
func (s *BaseReturns) Quote(ctx context.Context, chain *chainassets.Service, actor user.Actor, share, hash string) error {
	if actor.UserID <= 0 {
		return apperror.New(apperror.Unauthenticated, nil)
	}
	r, err := findReturn(ctx, s.conn, hash, actor.UserID, share, false)
	if err != nil {
		return err
	}
	if r.Responsibility != bm.CombinedReturnPayer || r.PayoutId.Valid {
		return returnConflict("no refund fee quote available")
	}
	q, err := chain.QuoteBaseReturn(ctx, actor.UserID, r.AssetID, r.Collector, r.From, r.Amount)
	if err != nil {
		return err
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return err
	}
	res, err := s.conn.ExecCtx(ctx, `UPDATE merchant_combined_base_return SET fee_quote_idx=?,fee_cap_wei=?,fee_cap_usd=?,usd_per_eth=?,quote_expires_at=?,authorized_at=NULL
 WHERE id=? AND payout_id IS NULL AND fee_hold_id IS NULL AND fee_quote_idx <=> ? AND authorized_at <=> ? AND UTC_TIMESTAMP(3)<?`,
		hex.EncodeToString(nonce[:]), q.Wei, q.USD, q.Rate, q.Expires.UTC(), r.Id, r.FeeQuoteIdx, r.AuthorizedAt, q.Expires.UTC())
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return returnConflict("refund quote changed")
	}
	return nil
}
func (s *BaseReturns) Authorize(ctx context.Context, users *user.Service, actor user.Actor, share, hash, quote, cap, rule string) error {
	if rule != BaseReturnCumulative || !idxSyntax.MatchString(quote) {
		return returnConflict("explicit cumulative refund fee consent required")
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if _, err := users.CheckActorInSession(ctx, tx, actor); err != nil {
			return err
		}
		r, err := findReturn(ctx, sqlx.NewSqlConnFromSession(tx), hash, actor.UserID, share, true)
		if err != nil {
			return err
		}
		if r.Responsibility != bm.CombinedReturnPayer || r.FeeQuoteIdx.String != quote || !r.FeeCapUsd.Valid || r.FeeCapUsd.Decimal.StringFixed(2) != cap {
			return returnConflict("wrong Base refund authorization")
		}
		if r.AuthorizedAt.Valid {
			return nil
		}
		if !time.Now().Before(r.QuoteExpiresAt.Time) {
			return returnConflict("expired refund quote")
		}
		if r.FeeCapUsd.Decimal.IsPositive() {
			if err = s.ledger.CheckAvailableUSD(ctx, actor.UserID, r.FeeCapUsd.Decimal); err != nil {
				return err
			}
		}
		res, err := tx.ExecCtx(ctx, "UPDATE merchant_combined_base_return SET authorized_at=UTC_TIMESTAMP(3) WHERE id=? AND quote_expires_at>UTC_TIMESTAMP(3) AND payout_id IS NULL", r.Id)
		if err != nil {
			return err
		}
		if n, e := res.RowsAffected(); e != nil || n != 1 {
			return returnConflict("expired refund authorization")
		}
		return nil
	})
}
func (r BaseReturn) remaining() (*big.Int, error) {
	cap, ok := new(big.Int).SetString(r.FeeCapWei, 10)
	used, valid := new(big.Int).SetString(r.UsedWei, 10)
	if !ok || !valid || cap.Sign() <= 0 || used.Sign() < 0 || used.Cmp(cap) > 0 || !r.AuthorizedAt.Valid || !r.UsdPerEth.Valid || !r.FeeCapUsd.Valid || !decimal.NewFromBigInt(cap, -18).Mul(r.UsdPerEth.Decimal).Truncate(2).Equal(r.FeeCapUsd.Decimal) {
		return nil, returnConflict("invalid original refund authorization")
	}
	return cap.Sub(cap, used), nil
}
