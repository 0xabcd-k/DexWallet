package backoffice

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	dm "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type BaseRefundAttempt struct {
	Attempt int    `db:"attempt"`
	Hash    string `db:"tx_hash"`
	FeeWei  string `db:"fee_wei"`
}

type MerchantBaseStatus struct {
	PaymentCapUSD           string              `db:"payment_cap"`
	ChangeCapUSD            string              `db:"change_cap"`
	PaymentOutcome          string              `db:"payment_outcome"`
	ChangeOutcome           string              `db:"change_outcome"`
	PaymentChargedUSD       string              `db:"payment_charged"`
	ChangeChargedUSD        string              `db:"change_charged"`
	PriorRefunds            []BaseRefundAttempt `db:"-"`
	OutsideWei, RoundingUSD string              `db:"-"`
	AssetID                 string              `db:"asset_id"`
	State                   string              `db:"state"`
	Hash                    string              `db:"hash"`
	FeeWei                  string              `db:"fee_wei"`
	Gross                   string              `db:"gross"`
	Charged                 string              `db:"charged"`
	Refund                  string              `db:"refund"`
	RefundState             string              `db:"refund_state"`
	RefundFeeWei            string              `db:"refund_fee_wei"`
	RefundHash              string              `db:"refund_hash"`
	SettledAt               sql.NullTime        `db:"settled_at"`
}

func (s *Service) basePaymentStatus(ctx context.Context, quote string, payer int64) (r MerchantBaseStatus, err error) {
	var record struct {
		MerchantBaseStatus
		Snapshot      string `db:"snapshot"`
		RefundAttempt int    `db:"refund_attempt"`
	}
	err = s.store.conn.QueryRowCtx(ctx, &record, `SELECT COALESCE(CAST(m.cap_usd AS CHAR),'') AS payment_cap,COALESCE(CAST(c.cap_usd AS CHAR),'') AS change_cap,
 COALESCE(m.outcome,'') AS payment_outcome,COALESCE(c.outcome,'') AS change_outcome,
 COALESCE(CAST(m.charged_usd AS CHAR),'') AS payment_charged,COALESCE(CAST(c.charged_usd AS CHAR),'') AS change_charged,
 o.asset_id,o.state,COALESCE(o.tx_hash,'') AS hash,o.actual_fee_wei AS fee_wei,
 q.snapshot_json->>'$.PayQuantity' AS gross,q.snapshot_json AS snapshot,b.refund_attempt,
 b.charged_atoms AS charged,b.refund_atoms AS refund,
 CASE WHEN b.refund_atoms='' THEN '' WHEN b.refund_atoms='0' THEN 'none' ELSE COALESCE(p.state,'pending') END AS refund_state,
 COALESCE(p.tx_hash,'') AS refund_hash, COALESCE(p.merchant_return_fee_wei,rt.fee_atoms,'') AS refund_fee_wei,b.settled_at
 FROM merchant_base_payment b JOIN base_deposit_order o USING(quote_idx) JOIN deposit_quote_confirmation q USING(quote_idx)
 LEFT JOIN merchant_base_gas_grant m ON m.quote_idx=b.quote_idx AND m.purpose='payment'
 LEFT JOIN merchant_base_gas_grant c ON c.quote_idx=b.quote_idx AND c.purpose='change'
 LEFT JOIN base_payout p ON p.request_key=CONCAT('merchant-change:',b.quote_idx,':',b.refund_attempt)
 LEFT JOIN chain_observed_transaction rt ON p.state='confirmed' AND rt.network=? AND rt.signature=p.tx_hash AND rt.fee_payer=LOWER(p.sender)
 WHERE b.quote_idx=? AND b.payer_id=?`, chainassets.BaseSepolia, quote, payer)
	if errors.Is(err, sql.ErrNoRows) {
		return MerchantBaseStatus{}, nil
	}
	if err != nil {
		return r, err
	}
	r = record.MerchantBaseStatus
	// A retry only follows a finalized revert. The latest attempt above and
	// the upper bound for its immutable predecessors came from one DB read.
	if record.RefundAttempt > 0 {
		prefix := chainsend.MerchantChangePrefix + quote + ":"
		err = s.store.conn.QueryRowsCtx(ctx, &r.PriorRefunds, `SELECT CAST(SUBSTRING_INDEX(p.request_key,':',-1) AS UNSIGNED) AS attempt,
			p.tx_hash,COALESCE(p.merchant_return_fee_wei,'') AS fee_wei FROM base_payout p
			WHERE p.request_key LIKE CONCAT(?, '%') AND p.state='failed'
			AND CAST(SUBSTRING_INDEX(p.request_key,':',-1) AS UNSIGNED) < ? ORDER BY attempt`, prefix, record.RefundAttempt)
		if err != nil {
			return r, err
		}
		if len(r.PriorRefunds) != record.RefundAttempt {
			return r, errors.New("incomplete merchant change attempt history")
		}
		for i, attempt := range r.PriorRefunds {
			if attempt.Attempt != i {
				return r, errors.New("inconsistent merchant change attempt sequence")
			}
		}
	}
	if r.State == deposit.BaseCredited {
		var q chainassets.DepositPreview
		if err = json.Unmarshal([]byte(record.Snapshot), &q); err != nil {
			return r, err
		}
		terms, err := q.MerchantBasePayment()
		if err != nil {
			return r, err
		}
		wei, ok := new(big.Int).SetString(r.FeeWei, 10)
		if !ok || wei.Sign() < 0 {
			return r, errors.New("invalid final merchant Base fee")
		}
		outside, rounding := terms.FeeDifference(wei)
		r.OutsideWei, r.RoundingUSD = outside.String(), rounding.String()
	}
	decimals := int32(6)
	if r.AssetID == chainassets.BaseSepoliaETH {
		decimals = 18
	}
	for _, v := range []*string{&r.Charged, &r.Refund} {
		if *v == "" {
			continue
		}
		atoms, err := decimal.NewFromString(*v)
		if err != nil {
			return r, err
		}
		*v = atoms.Shift(-decimals).String()
	}
	return r, nil
}

func reserveMerchantBase(ctx context.Context, conn sqlx.SqlConn, row *model.MerchantOrder, payer int64, q chainassets.DepositPreview, signature string, now time.Time) error {
	_, err := dm.NewBaseDepositOrderModel(conn).Insert(ctx, &dm.BaseDepositOrder{QuoteIdx: q.QuoteIdx, AssetId: q.AssetID, UserSignature: signature, State: deposit.Accepted, Sponsor: strings.ToLower(q.FeePayer), AcceptedAt: now})
	if err != nil {
		return err
	}
	if _, err = conn.ExecCtx(ctx, "INSERT INTO merchant_base_payment(quote_idx,order_id,payer_id,accepted_at) VALUES(?,?,?,?)", q.QuoteIdx, row.Id, payer, now); err != nil {
		return err
	}
	_, err = conn.ExecCtx(ctx, "UPDATE merchant_order SET state=?,ton_quote_idx=NULL,base_quote_idx=?,sol_quote_idx=NULL,sol_payer_id=NULL,sol_accepted_at=NULL WHERE id=?", OrderProcessing, q.QuoteIdx, row.Id)
	row.TonQuoteIdx = sql.NullString{}
	row.State, row.BaseQuoteIdx = OrderProcessing, sql.NullString{String: q.QuoteIdx, Valid: true}
	row.SolQuoteIdx, row.SolPayerId, row.SolAcceptedAt = sql.NullString{}, sql.NullInt64{}, sql.NullTime{}
	return err
}
