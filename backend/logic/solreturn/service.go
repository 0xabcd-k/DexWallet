package solreturn

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type Service struct {
	conn   sqlx.SqlConn
	tx     *transaction.Runner
	ledger *account.Service
}

func New(conn sqlx.SqlConn, tx *transaction.Runner, ledger *account.Service) *Service {
	return &Service{conn, tx, ledger}
}

const (
	SuccessOnly = "success_only"
	Cumulative  = "cumulative_v1"
)

type Key struct {
	Signature   string
	Instruction int
}
type Case struct {
	model.MerchantCombinedSolReturn
	Signature        string         `db:"incoming_signature"`
	Instruction      int            `db:"instruction_index"`
	AssetID          string         `db:"asset_id"`
	Mint             string         `db:"mint"`
	Funded           sql.NullInt64  `db:"funded"`
	Atoms            string         `db:"amount_atoms"`
	Source           string         `db:"source_owner"`
	Snapshot         string         `db:"snapshot_json"`
	Payer            int64          `db:"payer_id"`
	ActiveNetworkFee sql.NullInt64  `db:"active_network_fee"`
	ActiveFeeBearer  sql.NullString `db:"active_fee_bearer"`
	PriorPayerFee    int64          `db:"prior_payer_fee"`
	PayoutOutcome    sql.NullString `db:"payout_outcome"`
	PayoutRecovery   sql.NullString `db:"payout_recovery"`
	PayoutSignature  sql.NullString `db:"payout_signature"`
}

const caseSelect = `SELECT r.*,t.signature AS incoming_signature,e.instruction_index,e.asset_id,e.mint,p.ata_funding_lamports AS funded,e.amount_atoms,e.source_owner,c.snapshot_json,c.payer_id,p.signature AS payout_signature,(SELECT COALESCE(SUM(old.network_fee),0) FROM merchant_sol_return_attempt old WHERE old.return_id=r.id AND old.fee_bearer='payer') AS prior_payer_fee,p.recovery_state AS payout_recovery,a.outcome AS payout_outcome,a.network_fee AS active_network_fee,a.fee_bearer AS active_fee_bearer
 FROM merchant_combined_sol_return r JOIN chain_transfer_event e ON e.id=r.event_id JOIN chain_observed_transaction t ON t.id=e.transaction_id
 JOIN merchant_combined_sol_quote c ON c.id=r.attempt_id JOIN merchant_order m ON m.id=c.order_id LEFT JOIN solana_payout p ON p.id=r.payout_id LEFT JOIN merchant_sol_return_attempt a ON a.payout_id=p.id `

func (s *Service) List(ctx context.Context, payer int64, share string) ([]Case, error) {
	var out []Case
	err := s.conn.QueryRowsCtx(ctx, &out, caseSelect+"WHERE c.payer_id=? AND m.share_token=? ORDER BY r.id DESC", payer, share)
	return out, err
}
func find(ctx context.Context, conn sqlx.SqlConn, key Key, payer int64, share string, lock bool) (Case, error) {
	var r Case
	q := caseSelect + "WHERE t.network=? AND t.signature=? AND e.instruction_index=?"
	args := []any{chainassets.SolanaDevnet, key.Signature, key.Instruction}
	if payer != 0 {
		q += " AND c.payer_id=? AND m.share_token=?"
		args = append(args, payer, share)
	}
	if lock {
		q += " FOR UPDATE"
	}
	err := conn.QueryRowCtx(ctx, &r, q, args...)
	if errors.Is(err, sql.ErrNoRows) {
		err = apperror.New(apperror.NotFound, err)
	}
	return r, err
}
func conflict(msg string) error { return apperror.New(apperror.Conflict, errors.New(msg)) }
func (r Case) origin() (chainassets.DepositPreview, error) {
	var q chainassets.DepositPreview
	err := json.Unmarshal([]byte(r.Snapshot), &q)
	validAsset := (r.AssetID == chainassets.SolanaDevnetSOL && r.Mint == "") || (r.AssetID == chainassets.SolanaDevnetUSDC && r.Mint == chainassets.DevnetUSDCMint)
	if err == nil && (r.Eligibility != model.CombinedReturnVerified || !validAsset || q.AssetID != r.AssetID || q.WalletAddress != r.Source || q.FeePayer == r.Source) {
		err = conflict("unverified SOL return wallet")
	}
	return q, err
}
func (s *Service) Find(ctx context.Context, k Key) (Case, error) {
	return find(ctx, s.conn, k, 0, "", false)
}
func (s *Service) Review(ctx context.Context, k Key, fault, operator, reason string) (Case, error) {
	operator, reason = strings.TrimSpace(operator), strings.TrimSpace(reason)
	if (fault != model.CombinedReturnPayer && fault != model.CombinedReturnPlatform) || operator == "" || reason == "" || utf8.RuneCountInString(operator) > 96 || utf8.RuneCountInString(reason) > 512 {
		return Case{}, errors.New("verified responsibility, operator and supporting evidence required")
	}
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		r, e := find(ctx, sqlx.NewSqlConnFromSession(tx), k, 0, "", true)
		if e != nil {
			return e
		}
		if _, e = r.origin(); e != nil {
			return e
		}
		if r.ReviewedAt.Valid {
			if r.Responsibility == fault && r.ReviewedBy == operator && r.ReviewReason == reason {
				return nil
			}
			return conflict("existing return decision differs")
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_combined_sol_return SET responsibility=?,reviewed_by=?,review_reason=?,reviewed_at=UTC_TIMESTAMP(3) WHERE id=?", fault, operator, reason, r.Id)
		return e
	})
	if err != nil {
		return Case{}, err
	}
	return s.Find(ctx, k)
}
func (s *Service) Quote(ctx context.Context, chain *chainassets.Service, actor user.Actor, share string, k Key) (Case, error) {
	if actor.UserID <= 0 {
		return Case{}, apperror.New(apperror.Unauthenticated, nil)
	}
	r, err := find(ctx, s.conn, k, actor.UserID, share, false)
	if err != nil {
		return Case{}, err
	}
	if r.Responsibility != model.CombinedReturnPayer || r.PayoutId.Valid {
		return Case{}, conflict("payer return quote unavailable")
	}
	q, err := r.origin()
	if err != nil {
		return Case{}, err
	}
	quote, err := chain.QuoteSolReturn(ctx, actor.UserID, q.AssetID, q.FeePayer, r.Source, r.Atoms)
	if err != nil {
		return Case{}, err
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return Case{}, err
	}
	// An explicit re-quote supersedes previous consent only while no payout or hold exists.
	result, err := s.conn.ExecCtx(ctx, `UPDATE merchant_combined_sol_return SET fee_quote_idx=?,fee_cap_usd=?,fee_cap_lamports=?,funding_cap_lamports=?,funding_cap_usd=?,usd_per_sol=?,quote_expires_at=?,authorized_at=NULL,fee_rule='success_only'
 WHERE id=? AND payout_id IS NULL AND responsibility=? AND fee_quote_idx <=> ? AND authorized_at <=> ? AND UTC_TIMESTAMP(3)<?`,
		hex.EncodeToString(nonce[:]), quote.USD, quote.Fee, quote.Funding, quote.FundingUSD, quote.Rate, quote.Expires.UTC(), r.Id, model.CombinedReturnPayer, r.FeeQuoteIdx, r.AuthorizedAt, quote.Expires.UTC())
	if err != nil {
		return Case{}, err
	}
	if n, e := result.RowsAffected(); e != nil || n != 1 {
		return Case{}, conflict("return quote changed")
	}
	return find(ctx, s.conn, k, actor.UserID, share, false)
}
func (s *Service) Authorize(ctx context.Context, users *user.Service, actor user.Actor, share string, k Key, quote, cap, fundingCap, rule string) (Case, error) {
	if rule == "" {
		rule = SuccessOnly
	}
	if rule != SuccessOnly && rule != Cumulative {
		return Case{}, conflict("unknown refund fee rule")
	}
	if len(quote) != 32 {
		return Case{}, conflict("original return quote required")
	}
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if _, e := users.CheckActorInSession(ctx, tx, actor); e != nil {
			return e
		}
		r, e := find(ctx, sqlx.NewSqlConnFromSession(tx), k, actor.UserID, share, true)
		if e != nil {
			return e
		}
		if r.Responsibility != model.CombinedReturnPayer || r.FeeQuoteIdx.String != quote || !r.FeeCapUsd.Valid || r.FeeCapUsd.Decimal.StringFixed(2) != cap {
			return conflict("return fee differs from consent")
		}
		if r.AssetID == chainassets.SolanaDevnetUSDC && (rule != Cumulative || fundingCap != r.FundingCapUsd.StringFixed(2)) {
			return conflict("separate USDC return funding consent required")
		}
		if r.AuthorizedAt.Valid {
			if r.FeeRule != rule {
				return conflict("original fee authorization differs")
			}
			return nil
		}
		if !r.QuoteExpiresAt.Valid || !time.Now().Before(r.QuoteExpiresAt.Time) {
			return conflict("return quote expired")
		}
		if total := r.FeeCapUsd.Decimal.Add(r.FundingCapUsd); total.IsPositive() {
			if e = s.ledger.CheckAvailableUSD(ctx, actor.UserID, total); e != nil {
				return e
			}
		}
		res, e := tx.ExecCtx(ctx, "UPDATE merchant_combined_sol_return SET authorized_at=UTC_TIMESTAMP(3),fee_rule=? WHERE id=? AND quote_expires_at>UTC_TIMESTAMP(3) AND payout_id IS NULL", rule, r.Id)
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return conflict("return quote expired")
		}
		return nil
	})
	if err != nil {
		return Case{}, err
	}
	return find(ctx, s.conn, k, actor.UserID, share, false)
}

type PriorAttempt struct {
	Signature  string `db:"signature"`
	Outcome    string `db:"outcome"`
	NetworkFee int64  `db:"network_fee"`
	Bearer     string `db:"fee_bearer"`
}

// Include only predecessors of the payout the payer just read. A concurrent retry
// will appear together with its replacement on the following refresh.
func (s *Service) PriorAttempts(ctx context.Context, r Case) ([]PriorAttempt, error) {
	if !r.PayoutId.Valid {
		return nil, nil
	}
	var out []PriorAttempt
	err := s.conn.QueryRowsCtx(ctx, &out, `SELECT p.signature,a.outcome,a.network_fee,a.fee_bearer FROM merchant_sol_return_attempt a
 JOIN solana_payout p ON a.payout_id=p.id WHERE a.return_id=? AND a.replacement_id IS NOT NULL AND a.replacement_id<=? ORDER BY a.payout_id`, r.Id, r.PayoutId.Int64)
	return out, err
}
