package paymentreview

import (
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
)

const (
	Receipt        = "receipt"
	Withdrawal     = "withdrawal"
	SolPayout      = "out_sol"
	BasePayout     = "out_base"
	TONPayout      = "out_ton"
	Settlement     = "settlement"
	merchantPaying = "paying"
)

// Inbound events are scoped to registered addresses. Claims on individual
// events and transactions reserved for sponsored payments have their own desks.
const unclaimed = ` FROM chain_transfer_event e
 JOIN chain_observed_transaction x ON x.id=e.transaction_id
 JOIN chain_receive_address a ON a.network=x.network AND a.owner=e.recipient_owner
 LEFT JOIN chain_receive_request c ON c.matched_event_id=e.id
 LEFT JOIN merchant_combined_sol_return sr ON sr.event_id=e.id
 LEFT JOIN merchant_combined_base_return br ON br.event_id=e.id
 LEFT JOIN merchant_ton_fee_quote tr ON tr.return_event_id=e.id
 LEFT JOIN sol_deposit_order sd ON x.network='` + chainassets.SolanaDevnet + `' AND sd.tx_signature=x.signature
 LEFT JOIN base_deposit_order bd ON x.network='` + chainassets.BaseSepolia + `' AND bd.tx_hash=x.signature
 LEFT JOIN tron_deposit_order nd ON x.network='` + chainassets.TRONNile + `' AND nd.tx_id=x.signature
 LEFT JOIN ton_deposit_order td ON x.network='` + chainassets.TONTestnet + `' AND td.receive_hash=x.signature
 WHERE c.id IS NULL AND sr.event_id IS NULL AND br.event_id IS NULL AND tr.return_event_id IS NULL
 AND sd.id IS NULL AND bd.id IS NULL AND nd.id IS NULL AND td.id IS NULL`

type exceptionSource struct {
	id, signature, created, live string
}

func paying(table, ref string) exceptionSource {
	return exceptionSource{"p.id", ref, "p.submitted_at", " FROM " + table + " p WHERE p.state='" + merchantPaying + "' AND " + ref + "<>''"}
}

var exceptionSources = map[string]exceptionSource{
	Receipt:    {"e.id", "x.signature", "e.created_at", unclaimed},
	Withdrawal: {"p.id", "p.tx_signature", "p.created_at", ` FROM usd_withdrawal p WHERE p.status='` + withdrawal.Executing + `' AND p.tx_signature<>''`},
	SolPayout:  paying("merchant_sol_refund", "p.payout_signature"),
	BasePayout: paying("merchant_base_refund", "p.payout_hash"),
	TONPayout:  paying("merchant_ton_refund", "p.body_hash"),
	Settlement: paying("merchant_sol_settlement", "p.payout_signature"),
}

func (s exceptionSource) lockSQL() string {
	return "SELECT " + s.signature + " signature" + s.live + " AND " + s.id + "=? AND " + s.signature + "=? FOR UPDATE"
}

// Select the page before fetching any transaction evidence. Unassigned items
// are immediately due. A handoff changes priority but never resolves a case.
func ExceptionPageSQL(receipts, dueOnly bool) string {
	kinds := []string{Withdrawal, SolPayout, BasePayout, TONPayout, Settlement}
	if receipts {
		kinds = []string{Receipt}
	}
	var queries []string
	for _, kind := range kinds {
		s := exceptionSources[kind]
		queries = append(queries, "SELECT '"+kind+"' kind,"+s.id+" source_id,"+s.signature+" signature,"+s.created+" created_at"+s.live)
	}
	filter := ""
	if dueOnly {
		filter = " WHERE n.id IS NULL OR n.next_check_at<=?"
	}
	return `SELECT k.*,COALESCE(n.revision,0) revision,COALESCE(n.operator_name,'') operator_name,
       COALESCE(n.owner_name,'') owner_name,COALESCE(n.missing_evidence,'') missing_evidence,n.next_check_at,
       COALESCE(n.next_check_at,k.created_at) priority_at
     FROM (` + strings.Join(queries, " UNION ALL ") + `) k
     LEFT JOIN merchant_sol_evidence_review n ON n.id=(
       SELECT id FROM merchant_sol_evidence_review WHERE attempt_kind=k.kind AND source_id=k.source_id
       AND signature=k.signature ORDER BY revision DESC LIMIT 1)` + filter + `
     ORDER BY priority_at,k.kind,k.source_id LIMIT ? OFFSET ?`
}
