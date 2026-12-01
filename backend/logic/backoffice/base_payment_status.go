package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	dm "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type MerchantBaseStatus struct {
	AssetID     string       `db:"asset_id"`
	State       string       `db:"state"`
	Hash        string       `db:"hash"`
	FeeWei      string       `db:"fee_wei"`
	Gross       string       `db:"gross"`
	Charged     string       `db:"charged"`
	Refund      string       `db:"refund"`
	RefundState string       `db:"refund_state"`
	RefundHash  string       `db:"refund_hash"`
	SettledAt   sql.NullTime `db:"settled_at"`
}

func (s *Service) basePaymentStatus(ctx context.Context, quote string, payer int64) (r MerchantBaseStatus, err error) {
	err = s.store.conn.QueryRowCtx(ctx, &r, `SELECT o.asset_id,o.state,COALESCE(o.tx_hash,'') AS hash,o.actual_fee_wei AS fee_wei,
 q.snapshot_json->>'$.PayQuantity' AS gross,
 b.charged_atoms AS charged,b.refund_atoms AS refund,
 CASE WHEN b.refund_atoms='' THEN '' WHEN b.refund_atoms='0' THEN 'none' ELSE COALESCE(p.state,'pending') END AS refund_state,
 COALESCE(p.tx_hash,'') AS refund_hash,b.settled_at
 FROM merchant_base_payment b JOIN base_deposit_order o USING(quote_idx) JOIN deposit_quote_confirmation q USING(quote_idx)
 LEFT JOIN base_payout p ON p.request_key=CONCAT('merchant-change:',b.quote_idx,':',b.refund_attempt)
 WHERE b.quote_idx=? AND b.payer_id=?`, quote, payer)
	if errors.Is(err, sql.ErrNoRows) {
		return MerchantBaseStatus{}, nil
	}
	if err != nil {
		return r, err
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
	_, err = conn.ExecCtx(ctx, "UPDATE merchant_order SET state=?,base_quote_idx=?,sol_quote_idx=NULL,sol_payer_id=NULL,sol_accepted_at=NULL WHERE id=?", OrderProcessing, q.QuoteIdx, row.Id)
	row.State, row.BaseQuoteIdx = OrderProcessing, sql.NullString{String: q.QuoteIdx, Valid: true}
	row.SolQuoteIdx, row.SolPayerId, row.SolAcceptedAt = sql.NullString{}, sql.NullInt64{}, sql.NullTime{}
	return err
}
