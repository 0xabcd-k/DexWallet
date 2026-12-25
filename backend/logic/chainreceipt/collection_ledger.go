package chainreceipt

import (
	"context"
	"fmt"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// CollectionJoins defines the original-asset subledger. The durable debit
// is a verified transfer to a registered collection address. The same event
// credits pending receipts until the unique request binding transfers it to
// that request. A split only transfers principal. Its recorded remainder
// stays pending even if the sender is subsequently registered internally.
// A whole refund has no matched request. Count its remaining balance once.
// Every join is to a unique key so one event contributes at most once.
const CollectionJoins = ` FROM chain_transfer_event e
  JOIN chain_observed_transaction x ON x.id=e.transaction_id
  JOIN chain_receive_address a ON a.network=x.network AND a.owner=e.recipient_owner
  LEFT JOIN chain_receive_address src ON src.network=x.network AND src.owner=e.source_owner
  LEFT JOIN chain_receive_request c ON c.matched_event_id=e.id
  LEFT JOIN chain_receipt_surplus z ON z.event_id=e.id
  LEFT JOIN chain_ton_surplus_return tsur ON tsur.event_id=e.id
  LEFT JOIN chain_base_surplus_return bsur ON bsur.event_id=e.id
  LEFT JOIN chain_sol_surplus_return sur ON sur.event_id=e.id
  LEFT JOIN merchant_combined_sol_return sr ON sr.event_id=e.id
  LEFT JOIN merchant_combined_base_return br ON br.event_id=e.id
  LEFT JOIN merchant_ton_fee_quote tr ON tr.return_event_id=e.id
  LEFT JOIN sol_deposit_order sd ON x.network='` + chainassets.SolanaDevnet + `' AND sd.tx_signature=x.signature
  LEFT JOIN base_deposit_order bd ON x.network='` + chainassets.BaseSepolia + `' AND bd.tx_hash=x.signature
  LEFT JOIN tron_deposit_order nd ON x.network='` + chainassets.TRONNile + `' AND nd.tx_id=x.signature
  LEFT JOIN ton_deposit_order td ON x.network='` + chainassets.TONTestnet + `' AND td.receive_hash=x.signature`

// Share the same exclusion rules with reconciliation, which also shows
// excluded events separately and checks for overlapping assignments.
const NoDedicatedCollection = `sr.event_id IS NULL AND br.event_id IS NULL AND tr.return_event_id IS NULL
   AND sd.id IS NULL AND bd.id IS NULL AND nd.id IS NULL AND td.id IS NULL`

const NoCollectionPayout = `(x.network<>'` + chainassets.SolanaDevnet + `' OR NOT EXISTS (
       SELECT 1 FROM solana_payout p WHERE p.sender=e.source_owner AND p.signature=x.signature))
   AND (x.network<>'` + chainassets.BaseSepolia + `' OR NOT EXISTS (
       SELECT 1 FROM base_payout p WHERE p.sender=e.source_owner AND p.tx_hash=x.signature))
   AND (x.network<>'` + chainassets.TRONNile + `' OR NOT EXISTS (
       SELECT 1 FROM tron_payout p WHERE p.sender=e.source_owner AND p.tx_id=x.signature))
   AND (x.network<>'` + chainassets.TONTestnet + `' OR NOT EXISTS (
       SELECT 1 FROM chain_send_intent p WHERE p.network=x.network AND p.sender=e.source_owner
         AND p.signed_boc IS NOT NULL))`

const CollectionSources = CollectionJoins + `
 WHERE NOT EXISTS (SELECT 1 FROM chain_receipt_supplement spair WHERE spair.second_event_id=e.id AND spair.confirmed_at IS NOT NULL)
   AND (z.event_id IS NOT NULL OR (` + NoDedicatedCollection + ` AND ` + NoCollectionPayout + `))`

const CollectionOutstanding = `((c.id IS NULL AND z.event_id IS NULL) OR (z.event_id IS NOT NULL AND COALESCE(sur.pending_atoms,bsur.pending_atoms,CAST(tsur.pending_atoms AS CHAR),z.excess_atoms)<>'0'))`
const PendingCollectionSources = CollectionSources + ` AND ` + CollectionOutstanding

type ReceiptLiability struct {
	Network, AssetID, Quantity string
	EventCount                 int64
}

// Amounts have up to 78 digits. MySQL DECIMAL supports 65. Sum two 39-digit
// limbs separately (a BIGINT row count adds at most 19 digits), then recombine
// before converting to display units. Never add across assets or networks.
const pendingBalances = `SELECT network,asset_id,MIN(decimals) places,MAX(decimals) max_places,
 COUNT(*) event_count,
 SUM(CAST(CONCAT('0',LEFT(atoms,GREATEST(0,CHAR_LENGTH(atoms)-39))) AS DECIMAL(39,0))) high_atoms,
 SUM(CAST(RIGHT(atoms,39) AS DECIMAL(39,0))) low_atoms
 FROM (SELECT x.network,e.asset_id,e.decimals,COALESCE(sur.pending_atoms,bsur.pending_atoms,CAST(tsur.pending_atoms AS CHAR),z.excess_atoms,e.amount_atoms) atoms` + PendingCollectionSources +
	` AND (src.id IS NULL OR z.event_id IS NOT NULL)) pending
 GROUP BY network,asset_id ORDER BY network,asset_id`

func PendingLiabilities(ctx context.Context, tx sqlx.Session) ([]ReceiptLiability, error) {
	var rows []struct {
		Network   string          `db:"network"`
		Asset     string          `db:"asset_id"`
		Places    int32           `db:"places"`
		MaxPlaces int32           `db:"max_places"`
		Count     int64           `db:"event_count"`
		High      decimal.Decimal `db:"high_atoms"`
		Low       decimal.Decimal `db:"low_atoms"`
	}
	if err := tx.QueryRowsCtx(ctx, &rows, pendingBalances); err != nil {
		return nil, err
	}
	out := make([]ReceiptLiability, 0, len(rows))
	for _, r := range rows {
		if r.Places != r.MaxPlaces {
			return nil, fmt.Errorf("inconsistent receipt decimals for %s on %s", r.Asset, r.Network)
		}
		quantity := r.High.Shift(39).Add(r.Low).Shift(-r.Places)
		out = append(out, ReceiptLiability{Network: r.Network, AssetID: r.Asset, Quantity: quantity.String(), EventCount: r.Count})
	}
	return out, nil
}
