package paymentreview

import (
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
)

const (
	Receipt        = "receipt"
	SolCredit      = "sol_credit"
	CreditScope    = "credit"
	Withdrawal     = "withdrawal"
	SolPayout      = "out_sol"
	BasePayout     = "out_base"
	TONPayout      = "out_ton"
	Settlement     = "settlement"
	merchantPaying = "paying"
)

// Collection events are keyed by event ID, even when one transaction
// contains several transfers. Keep the joins in the locking SELECT itself.
const unclaimed = chainreceipt.PendingCollectionSources

type exceptionSource struct {
	id, signature, created, live string
}

func paying(table, ref string) exceptionSource {
	return exceptionSource{"p.id", ref, "p.submitted_at", " FROM " + table + " p WHERE p.state='" + merchantPaying + "' AND " + ref + "<>''"}
}

// A merchant payment has its own settlement path, even if its chain leg
// finalized before the merchant voucher was posted.
const pendingCredits = deposit.SolCreditFrom + ` WHERE o.execution_state='` + deposit.SolFinalized + `'
 AND o.credit_voucher_id IS NULL AND o.tx_signature IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM merchant_order m WHERE m.sol_quote_idx=o.quote_idx)
 AND JSON_EXTRACT(IF(JSON_VALID(q.snapshot_json),q.snapshot_json,'{}'),'$.MerchantOrderIdx') IS NULL`

var exceptionSources = map[string]exceptionSource{
	SolCredit:  {"o.id", "o.tx_signature", "o.accepted_at", pendingCredits},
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
func ExceptionPageSQL(scope string, dueOnly, byEvent bool) string {
	kinds := []string{Withdrawal, SolPayout, BasePayout, TONPayout, Settlement}
	switch scope {
	case Receipt:
		kinds = []string{Receipt}
	case CreditScope:
		kinds = []string{SolCredit}
	}
	var queries []string
	for _, kind := range kinds {
		s := exceptionSources[kind]
		queries = append(queries, "SELECT '"+kind+"' kind,"+s.id+" source_id,"+s.signature+" signature,"+s.created+" created_at"+s.live)
	}
	var conditions []string
	if dueOnly {
		conditions = append(conditions, "(n.id IS NULL OR n.next_check_at<=?)")
	}
	if byEvent {
		conditions = append(conditions, "k.source_id=?")
	}
	filter := ""
	if len(conditions) > 0 {
		filter = " WHERE " + strings.Join(conditions, " AND ")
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
