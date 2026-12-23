package paymentreview

import (
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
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

// Collection events are keyed by event ID, even when one transaction
// contains several transfers. Keep the joins in the locking SELECT itself.
const unclaimed = chainreceipt.CollectionSources + " AND c.id IS NULL"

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
