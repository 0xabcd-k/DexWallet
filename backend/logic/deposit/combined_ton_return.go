package deposit

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Resolve the original wallets for both normal change and independent refunds.
// A refund never needs a successful merchant payment or another debit of principal.
func merchantReturnTerms(ctx context.Context, conn sqlx.Session, g *model.MerchantTonFeeQuote) (chainassets.DepositPreview, error) {
	var q chainassets.DepositPreview
	if !g.ReturnEventId.Valid {
		var raw string
		if err := conn.QueryRowCtx(ctx, &raw, "SELECT snapshot_json FROM deposit_quote_confirmation WHERE quote_idx=? AND user_id=?", g.QuoteIdx, g.PayerId); err != nil {
			return q, err
		}
		err := json.Unmarshal([]byte(raw), &q)
		return q, err
	}
	var terms chainreceipt.TONReturnTerms
	if err := json.Unmarshal([]byte(g.SnapshotJson), &terms); err != nil {
		return q, err
	}
	var row struct {
		Snapshot  string `db:"snapshot_json"`
		Recipient string `db:"recipient_owner"`
	}
	err := conn.QueryRowCtx(ctx, &row, `SELECT o.snapshot_json,e.recipient_owner FROM merchant_ton_fee_quote o
        JOIN chain_transfer_event e ON e.id=? JOIN chain_observed_transaction t ON t.id=e.transaction_id
        WHERE o.id=? AND o.order_id=? AND o.payer_id=? AND o.principal_hold_id IS NOT NULL
          AND t.network=? AND t.signature=? AND e.event_kind=? AND e.asset_id=? AND e.source_owner=? AND e.amount_atoms=?`,
		g.ReturnEventId.Int64, g.ReturnOriginId.Int64, g.OrderId, g.PayerId, chainassets.TONTestnet, terms.IncomingHash, chainreceipt.TONIncoming, chainassets.TONTestnetNative, terms.RefundAddress, strconv.FormatInt(g.ChangeDueNano.Int64, 10))
	if err != nil {
		return q, err
	}
	var original chainassets.MerchantTONPreview
	if err = json.Unmarshal([]byte(row.Snapshot), &original); err != nil {
		return q, err
	}
	if original.Execution == nil || original.Execution.AssetID != chainassets.TONTestnetNative || original.Execution.CombinedBalanceUSD == "" || original.Execution.GasUSDPerCoin != terms.USDPerTON || terms.FeeCapNano <= 0 {
		return q, errors.New("invalid original TON refund terms")
	}
	q = *original.Execution
	relay, err := q.TONRelay(nil, nil)
	if err != nil || relay.Sender != terms.RefundAddress || relay.Recipient != row.Recipient {
		return q, errors.New("TON return address mismatch")
	}
	q.QuoteIdx = g.QuoteIdx
	q.IndependentTONReturnNano = g.ChangeDueNano.Int64
	q.TONChangeBudget = decimal.New(terms.FeeCapNano, -9).String()
	q.TONChangeCapUSD = terms.FeeCapUSD
	return q, nil
}
