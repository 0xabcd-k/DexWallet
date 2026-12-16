package backoffice

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const TONReturnCumulative = "cumulative_v1"
const TONJettonReturnCumulative = "cumulative_jetton_v1"

type TONReturnConsent struct {
	IncomingHash, FeeCapUSD, Rule, AmountUSDT, ReserveCapNano string
}

type CombinedTONReturn struct {
	QuoteIdx    string    `db:"quote_idx"`
	Snapshot    string    `db:"snapshot_json"`
	Amount      string    `db:"amount_nano"`
	AmountUSDT  string    `db:"amount_usdt"`
	FundingNano string    `db:"funding_nano"`
	NetworkNano string    `db:"network_nano"`
	Authorized  bool      `db:"authorized"`
	ExpiresAt   time.Time `db:"expires_at"`
	Used        int64     `db:"used"`
	Failure     string    `db:"failure"`
	ReceiveHash string    `db:"receive_hash"`
	Charged     string    `db:"charged"`
}

func (s *Service) CombinedTONReturns(ctx context.Context, payer int64, share string) ([]CombinedTONReturn, error) {
	if !s.localPaymentsEnabled || !orderToken.MatchString(share) {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	var rows []CombinedTONReturn
	err := s.store.conn.QueryRowsCtx(ctx, &rows, `SELECT g.quote_idx,g.snapshot_json,COALESCE(CAST(g.change_due_nano AS CHAR),'') AS amount_nano,
        COALESCE(CAST(g.change_due_usdt AS CHAR),'') AS amount_usdt,COALESCE(CAST(c.funding_nano AS CHAR),'') AS funding_nano,
        COALESCE(CAST(c.fee_nano AS CHAR),'') AS network_nano,g.accepted_at IS NOT NULL AS authorized,g.expires_at,
        COALESCE(c.used_failure_nano,0) AS used,COALESCE(c.failure_state,'') AS failure,COALESCE(c.receive_hash,'') AS receive_hash,COALESCE(CAST(c.charged_usd AS CHAR),'') AS charged
        FROM merchant_order m JOIN merchant_ton_fee_quote g ON g.order_id=m.id LEFT JOIN merchant_ton_change c ON c.quote_idx=g.quote_idx
        WHERE m.share_token=? AND g.payer_id=? AND g.return_event_id IS NOT NULL ORDER BY g.id DESC`, share, payer)
	return rows, err
}

func (s *Service) AuthorizeCombinedTONReturn(ctx context.Context, actor user.Actor, share, idx string, consent TONReturnConsent) error {
	if !s.localPaymentsEnabled || !orderToken.MatchString(share) || !orderToken.MatchString(idx) || (consent.Rule != TONReturnCumulative && consent.Rule != TONJettonReturnCumulative) {
		return apperror.New(apperror.InvalidArgument, nil)
	}
	return s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		u, err := s.users.CheckActorInSession(ctx, tx, actor)
		if err != nil {
			return err
		}
		var g model.MerchantTonFeeQuote
		err = tx.QueryRowCtx(ctx, &g, `SELECT g.* FROM merchant_ton_fee_quote g JOIN merchant_order m ON m.id=g.order_id
            WHERE m.share_token=? AND g.payer_id=? AND g.quote_idx=? AND g.return_event_id IS NOT NULL FOR UPDATE`, share, u.Id, idx)
		if errors.Is(err, sql.ErrNoRows) {
			return apperror.New(apperror.NotFound, err)
		}
		if err != nil {
			return err
		}
		var terms chainreceipt.TONReturnTerms
		if err = json.Unmarshal([]byte(g.SnapshotJson), &terms); err != nil {
			return err
		}
		if terms.Responsibility != model.CombinedReturnPayer || terms.IncomingHash != consent.IncomingHash || terms.FeeCapUSD != consent.FeeCapUSD {
			return apperror.New(apperror.Conflict, nil)
		}
		if g.ChangeDueUsdt.Valid {
			if consent.Rule != TONJettonReturnCumulative || consent.AmountUSDT != g.ChangeDueUsdt.Decimal.StringFixed(6) || consent.ReserveCapNano != strconv.FormatInt(terms.ReserveCapNano, 10) {
				return apperror.New(apperror.Conflict, nil)
			}
		} else if consent.Rule != TONReturnCumulative || consent.AmountUSDT != "" || consent.ReserveCapNano != "" {
			return apperror.New(apperror.Conflict, nil)
		}
		if g.AcceptedAt.Valid {
			return nil
		}
		amount, err := decimal.NewFromString(terms.FeeCapUSD)
		if err != nil || amount.IsNegative() {
			return errors.New("invalid TON refund fee")
		}
		var hold sql.NullInt64
		if amount.IsPositive() {
			h, err := s.accounts.Hold(ctx, tx, account.HoldRequest{UserID: u.Id, BusinessType: account.BusinessCombinedTONReturn, BusinessID: g.Id, Amount: amount})
			if errors.Is(err, account.ErrInsufficientBalance) {
				return apperror.New(apperror.InsufficientBalance, err)
			}
			if err != nil {
				return err
			}
			hold = sql.NullInt64{Int64: h, Valid: true}
		}
		return combinedOneRow(tx.ExecCtx(ctx, `UPDATE merchant_ton_fee_quote SET change_hold_id=?,reserved_at=UTC_TIMESTAMP(3),accepted_at=UTC_TIMESTAMP(3)
            WHERE id=? AND accepted_at IS NULL AND expires_at>UTC_TIMESTAMP(3)`, hold, g.Id))
	})
}
