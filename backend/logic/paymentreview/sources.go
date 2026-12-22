package paymentreview

import (
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/solreturn"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
)

// Each query returns a single live execution per payment or independent
// receipt. Reuse the same predicates for display and the locking write.
type source struct {
	query    string
	identity string
}

func (s source) lockSQL() string {
	return s.query + " AND " + s.identity + " HAVING review_after<=UTC_TIMESTAMP(3) FOR UPDATE"
}

// The snapshot is immutable. Older Base and TON offers have no interval and
// use the fixed historical default, independent of today's channel config.
func deadline(start, snapshot, path string) string {
	fallback := strconv.FormatInt(chainassets.DefaultMerchantReviewDelay.Milliseconds(), 10)
	return "TIMESTAMPADD(MICROSECOND,1000*COALESCE(CAST(JSON_UNQUOTE(JSON_EXTRACT(" + snapshot + ",'" + path + "')) AS SIGNED)," + fallback + ")," + start + ")"
}

var sources = map[string]source{
	Payment: {
		`SELECT '` + Payment + `' kind,d.id source_id,m.id order_id,0 event_id,m.sol_quote_idx quote_idx,
     d.tx_signature signature,d.review_after,d.last_valid_height,
     COALESCE(JSON_EXTRACT(q.expiry_scan_json,'$.CheckedSlot'),0) checked_slot
   FROM sol_deposit_order d JOIN merchant_order m ON m.sol_quote_idx=d.quote_idx
   LEFT JOIN merchant_combined_sol_quote q ON q.id=m.combined_attempt_id AND q.order_id=m.id AND q.quote_idx=d.quote_idx
   WHERE m.state='` + bm.OrderProcessing + `' AND (m.combined_attempt_id IS NULL OR q.state='` + bm.CombinedSolAccepted + `')
     AND d.tx_signature IS NOT NULL AND d.finalized_slot=0
     AND d.execution_state IN ('` + deposit.SolSigned + `','` + deposit.SolSubmitted + `','` + deposit.SolReview + `')`,
		"d.id=? AND d.tx_signature=?",
	},
	Refund: {
		`SELECT '` + Refund + `' kind,p.id source_id,q.order_id,r.event_id,q.quote_idx,p.signature,
     TIMESTAMPADD(MICROSECOND,1000*(CAST(JSON_UNQUOTE(JSON_EXTRACT(q.snapshot_json,'$.SolReviewAt')) AS SIGNED)-
       CAST(JSON_UNQUOTE(JSON_EXTRACT(q.snapshot_json,'$.ExpiresAt')) AS SIGNED)),p.created_at) review_after,
     p.last_valid_height,COALESCE(JSON_EXTRACT(a.scan_json,'$.CheckedSlot'),0) checked_slot
   FROM merchant_combined_sol_return r JOIN merchant_sol_return_attempt a ON a.payout_id=r.payout_id AND a.return_id=r.id
   JOIN solana_payout p ON p.id=a.payout_id JOIN merchant_combined_sol_quote q ON q.id=r.attempt_id
   WHERE r.returned_at IS NULL AND a.outcome='` + solreturn.Pending + `'`,
		"p.id=? AND p.signature=?",
	},
	BasePayment: {
		`SELECT '` + BasePayment + `' kind,d.id source_id,b.order_id,0 event_id,b.quote_idx,d.tx_hash signature,
     ` + deadline("q.quote_expires_at", "q.snapshot_json", "$.MerchantReviewDelayMS") + ` review_after,0 last_valid_height,0 checked_slot
   FROM base_deposit_order d JOIN merchant_base_payment b ON b.quote_idx=d.quote_idx
   JOIN deposit_quote_confirmation q ON q.quote_idx=b.quote_idx
   JOIN merchant_order m ON m.id=b.order_id AND m.base_quote_idx=b.quote_idx
   WHERE m.state='` + bm.OrderProcessing + `' AND b.settled_at IS NULL AND d.tx_hash IS NOT NULL
     AND d.state IN ('` + deposit.BaseSigned + `','` + deposit.BaseReview + `') AND d.actual_fee_wei='' AND d.finalized_height=0`,
		"d.id=? AND d.tx_hash=?",
	},
	BaseRefund: {
		`SELECT '` + BaseRefund + `' kind,p.id source_id,q.order_id,r.event_id,q.quote_idx,p.tx_hash signature,
     ` + deadline("p.created_at", "q.snapshot_json", "$.MerchantReviewDelayMS") + ` review_after,0 last_valid_height,0 checked_slot
   FROM merchant_combined_base_return r JOIN merchant_combined_base_quote q ON q.id=r.attempt_id
   JOIN base_payout p ON p.id=r.payout_id
   WHERE r.returned_at IS NULL AND p.tx_hash<>'' AND p.state IN ('` + chainsend.Signed + `','` + chainsend.BroadcastUnknown + `','` + chainsend.Submitted + `')`,
		"p.id=? AND p.tx_hash=?",
	},
	TONPayment: {
		`SELECT '` + TONPayment + `' kind,d.id source_id,q.order_id,0 event_id,q.quote_idx,d.dispatch_hash signature,
     ` + deadline("q.expires_at", "q.snapshot_json", "$.Execution.MerchantReviewDelayMS") + ` review_after,0 last_valid_height,0 checked_slot
   FROM ton_deposit_order d JOIN merchant_ton_fee_quote q ON q.quote_idx=d.quote_idx
   JOIN merchant_order m ON m.id=q.order_id AND m.ton_quote_idx=q.quote_idx
   WHERE m.state='` + bm.OrderProcessing + `' AND q.accepted_at IS NOT NULL AND q.return_event_id IS NULL
     AND d.state IN ('` + deposit.TonSigned + `','` + deposit.TonReview + `') AND d.dispatch_hash IS NOT NULL
     AND d.execution_failed=0 AND d.receive_hash IS NULL AND d.actual_fee_nano IS NULL`,
		"d.id=? AND d.dispatch_hash=?",
	},
	TONRefund: {
		// Re-signing replaces the body in-place. Its validity boundary, in UTC,
		// belongs to the current body even if the first broadcast is still unknown.
		`SELECT '` + TONRefund + `' kind,q.id source_id,q.order_id,q.return_event_id event_id,q.quote_idx,c.body_hash signature,
     ` + deadline("TIMESTAMPADD(SECOND,c.valid_until,CAST('1970-01-01' AS DATETIME))", "o.snapshot_json", "$.Execution.MerchantReviewDelayMS") + ` review_after,0 last_valid_height,0 checked_slot
   FROM merchant_ton_fee_quote q JOIN merchant_ton_fee_quote o ON o.id=q.return_origin_id AND o.order_id=q.order_id AND o.payer_id=q.payer_id
   JOIN merchant_ton_change c ON c.quote_idx=q.quote_idx
   WHERE q.return_event_id IS NOT NULL AND c.receive_hash IS NULL AND c.failure_state='' AND c.body_hash<>''`,
		"q.id=? AND c.body_hash=?",
	},
}

var solSQL = sources[Payment].query + " UNION ALL " + sources[Refund].query

// OpenSQL includes future review times so a read-only detail can show them.
var OpenSQL = solSQL + " UNION ALL " + sources[BasePayment].query + " UNION ALL " + sources[BaseRefund].query +
	" UNION ALL " + sources[TONPayment].query + " UNION ALL " + sources[TONRefund].query

func activeSQL(open string) string {
	return `SELECT s.*,COALESCE(h.revision,0) AS revision,COALESCE(h.owner_name,'') AS owner,
 COALESCE(h.missing_evidence,'') AS missing_evidence,COALESCE(h.next_check_at,s.review_after) AS due_at
 FROM (` + open + `) s
 LEFT JOIN merchant_sol_evidence_review h ON h.id=(SELECT n.id FROM merchant_sol_evidence_review n
 WHERE n.attempt_kind=s.kind AND n.source_id=s.source_id AND n.signature=s.signature ORDER BY n.revision DESC LIMIT 1)
 WHERE s.review_after<=UTC_TIMESTAMP(3)`
}

var ActiveSQL = activeSQL(OpenSQL)

// Preserve the combined-payment Devnet tool's scope and business 90 schema.
var combinedSolSQL = `SELECT s.*,JSON_UNQUOTE(JSON_EXTRACT(q.snapshot_json,'$.MerchantOrderIdx')) order_idx,
 COALESCE(t.signature,'') incoming_signature,COALESCE(e.instruction_index,0) instruction_index
 FROM (` + activeSQL(solSQL) + `) s JOIN merchant_combined_sol_quote q ON q.order_id=s.order_id AND q.quote_idx=s.quote_idx
 LEFT JOIN chain_transfer_event e ON e.id=s.event_id LEFT JOIN chain_observed_transaction t ON t.id=e.transaction_id`
