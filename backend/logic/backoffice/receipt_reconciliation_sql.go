package backoffice

import (
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
)

// Start at the transfer, before the pending queue's exclusions. Unique joins
// preserve the event position even for multiple transfers in one transaction.
// Only confirmed pairs move funds. A proposal can still expire or be replaced.
const receiptReconciliationSelect = `SELECT e.id event_id,x.network,e.asset_id,e.mint,e.decimals,x.signature,
 e.event_kind,e.instruction_index,e.amount_atoms,
 (x.network='` + chainassets.SolanaDevnet + `' AND EXISTS(SELECT 1 FROM solana_payout mp
   WHERE mp.signature=x.signature AND mp.sender=e.source_owner AND mp.request_key LIKE '` + chainreceipt.TreasuryMovePrefix + `%'))
 OR (x.network='` + chainassets.BaseSepolia + `' AND EXISTS(SELECT 1 FROM base_payout mp
   WHERE mp.tx_hash=x.signature AND mp.sender=e.source_owner AND mp.request_key LIKE '` + chainreceipt.TreasuryMovePrefix + `%'))
 OR (x.network='` + chainassets.TRONNile + `' AND EXISTS(SELECT 1 FROM tron_payout mp
   WHERE mp.network=x.network AND mp.tx_id=x.signature AND mp.sender=e.source_owner AND mp.request_key LIKE '` + chainreceipt.TreasuryMovePrefix + `%'))
 OR (x.network='` + chainassets.TONTestnet + `' AND EXISTS(SELECT 1 FROM chain_send_intent mp
   WHERE mp.network=x.network AND mp.recovery_receipt_hash=x.signature AND mp.sender=e.source_owner
     AND mp.recipient=e.recipient_owner AND mp.asset_id=e.asset_id AND mp.request_key LIKE '` + chainreceipt.TreasuryMovePrefix + `%')) internal_move,
 src.id IS NOT NULL internal_sender, NOT (` + chainreceipt.NoDedicatedCollection + `) dedicated,
 NOT (` + chainreceipt.NoCollectionPayout + `) platform_payout,
 (` + chainreceipt.CollectionOutstanding + `) outstanding,
 c.id IS NOT NULL matched, COALESCE(q.id,0) request_id,
 COALESCE(q.amount_atoms,'0') expected,
 COALESCE(q.address_id=a.id AND q.asset_id=e.asset_id AND q.payer_owner=e.source_owner,FALSE) request_ok,
 COALESCE(other.id,0) partner_id, COALESCE(other.amount_atoms,'0') partner_atoms,
 second_part.request_id IS NOT NULL second_part,
 first_part.request_id IS NOT NULL first_part,
 COALESCE(q.id=COALESCE(first_part.request_id,second_part.request_id)
   AND q.matched_event_id=COALESCE(first_part.first_event_id,second_part.first_event_id)
   AND x.network=COALESCE(first_part.network,second_part.network)
   AND other_tx.network=x.network AND other_tx.id<>x.id AND other.source_owner=e.source_owner
   AND other.recipient_owner=e.recipient_owner AND other.asset_id=e.asset_id
   AND other.mint=e.mint AND other.decimals=e.decimals,FALSE) pair_ok,
 z.refund_request_id IS NOT NULL whole, COALESCE(z.excess_atoms,'0') excess,
 (sur.event_id IS NOT NULL)+(bsur.event_id IS NOT NULL)+(tsur.event_id IS NOT NULL) return_count,
 COALESCE(sur.asset_id,bsur.asset_id,tsur.asset_id,'') return_asset,
 COALESCE(sur.state,bsur.state,tsur.state,'') return_state,
 COALESCE(sur.responsibility,bsur.responsibility,tsur.responsibility,'') bearer,
 COALESCE(sur.pending_atoms,bsur.pending_atoms,CAST(tsur.pending_atoms AS CHAR),z.excess_atoms,'0') remaining,
 COALESCE(CAST(sur.charged_atoms AS CHAR),bsur.charged_atoms,CAST(tsur.charged_atoms AS CHAR),'0') charged,
 COALESCE(sp.recovery_state,bp.recovery_state,tp.recovery_state,'') recovery,
 COALESCE(sp.id,bp.id,tp.id,0) payout_id,
 COALESCE(sp.recipient,bp.recipient,tp.recipient,'')=e.source_owner AND
 COALESCE(sp.asset_id,bp.asset_id,tp.asset_id,'')=e.asset_id AND
 COALESCE(sa.event_id,ba.event_id,ta.event_id,0)=e.id payout_ok,
 COALESCE(NULLIF(sp.token_atoms,''),sp.lamports,NULLIF(bp.token_atoms,''),bp.wei_amount,tp.amount_atoms,'0') sent
 ` + chainreceipt.CollectionJoins + `
 LEFT JOIN chain_receipt_supplement first_part ON first_part.first_event_id=e.id AND first_part.confirmed_at IS NOT NULL
 LEFT JOIN chain_receipt_supplement second_part ON second_part.second_event_id=e.id AND second_part.confirmed_at IS NOT NULL
 LEFT JOIN chain_transfer_event other ON other.id=COALESCE(first_part.second_event_id,second_part.first_event_id)
 LEFT JOIN chain_observed_transaction other_tx ON other_tx.id=other.transaction_id
 LEFT JOIN chain_receive_request q ON q.id=COALESCE(c.id,z.refund_request_id,first_part.request_id,second_part.request_id)
 LEFT JOIN solana_payout sp ON sp.id=sur.payout_id
 LEFT JOIN base_payout bp ON bp.id=bsur.payout_id
 LEFT JOIN chain_send_intent tp ON tp.id=tsur.intent_id
 LEFT JOIN chain_sol_surplus_attempt sa ON sa.payout_id=sp.id
 LEFT JOIN chain_base_surplus_attempt ba ON ba.payout_id=bp.id
 LEFT JOIN chain_ton_surplus_attempt ta ON ta.intent_id=tp.id
`

const receiptReconciliationSQL = receiptReconciliationSelect + ` WHERE e.id<=? ORDER BY e.id DESC LIMIT ?`
