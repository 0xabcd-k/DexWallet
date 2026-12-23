package backoffice

import (
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
)

// A document contributes one signed change to the payable. Retried settlements
// can have multiple vouchers but only one outstanding reservation.
const merchantDocumentsSQL = `WITH refunds(kind,source,id,order_id,state,voucher_id,reserved,charged,submitted_at) AS (
 SELECT '` + ReconcileBalanceRefund + `','` + string(account.BusinessMerchantRefund) + `',id,order_id,state,voucher_id,
    IF(state='` + RefundPending + `',amount_usd,0),amount_usd,created_at FROM merchant_balance_refund
 UNION ALL
 SELECT '` + ReconcileSolRefund + `','` + string(account.BusinessMerchantSolRefund) + `',id,order_id,state,voucher_id,
    balance_usd+principal_usd+fee_cap_usd+funding_cap_usd,
    balance_usd+principal_usd+charged_fee_usd+charged_funding_usd,submitted_at
 FROM merchant_sol_refund WHERE submitted_at IS NOT NULL
 UNION ALL
 SELECT '` + ReconcileBaseRefund + `','` + string(account.BusinessMerchantBaseRefund) + `',id,order_id,state,voucher_id,
    balance_usd+principal_usd+fee_cap_usd,
    balance_usd+principal_usd+charged_fee_usd,submitted_at
 FROM merchant_base_refund WHERE submitted_at IS NOT NULL
 UNION ALL
 SELECT '` + ReconcileTONRefund + `','` + string(account.BusinessMerchantTONRefund) + `',id,order_id,state,voucher_id,
    balance_usd+principal_usd+fee_cap_usd,
    balance_usd+principal_usd+charged_fee_usd,submitted_at
 FROM merchant_ton_refund WHERE submitted_at IS NOT NULL
), documents(kind,ref_id,merchant_id,order_no,expected,reserved,state,started_at,source,voucher_id) AS (
 SELECT '` + ReconcilePayment + `',o.id,o.merchant_id,o.order_no,IF(o.state='` + OrderPaid + `',o.amount_usd,0),0,o.state,o.created_at,
   '` + string(account.BusinessPayment) + `',b.voucher_id
 FROM merchant_order o LEFT JOIN merchant_balance_payment b ON b.id=o.id
 UNION ALL
 SELECT r.kind,r.id,o.merchant_id,o.order_no,IF(r.state='` + RefundCompleted + `',-r.charged,0),
    IF(r.state IN ('` + RefundCompleted + `','` + RefundRejected + `'),0,r.reserved),r.state,r.submitted_at,r.source,r.voucher_id
 FROM refunds r JOIN merchant_order o ON o.id=r.order_id
 UNION ALL
 SELECT '` + ReconcileSettlement + `',id,merchant_id,'',-charged_usd,
    IF(closed_at IS NULL AND state<>'` + SettlementRejected + `',amount_usd-charged_usd,0),
    state,submitted_at,'',NULL FROM merchant_sol_settlement WHERE submitted_at IS NOT NULL
)`

// Settlement fees use the payout/intent id. The final debit uses the settlement
// id. Verify the recorded voucher and source before attributing it.
const payableLinksSQL = merchantDocumentsSQL + `,
 attempts(network,settlement_id,attempt_id,voucher_id,success_type,fee_type) AS (
 SELECT '` + chainassets.SolanaDevnet + `',settlement_id,payout_id,voucher_id,'` + string(account.BusinessMerchantSolSettlement) + `','` + string(account.BusinessMerchantSolFee) + `'
 FROM merchant_sol_settlement_attempt WHERE voucher_id IS NOT NULL
 UNION ALL
 SELECT '` + chainassets.BaseSepolia + `',settlement_id,payout_id,voucher_id,'` + string(account.BusinessMerchantBaseSettlement) + `','` + string(account.BusinessMerchantBaseFee) + `'
 FROM merchant_base_settlement_attempt WHERE voucher_id IS NOT NULL
 UNION ALL
 SELECT '` + chainassets.TRONNile + `',settlement_id,payout_id,voucher_id,'` + string(account.BusinessMerchantNileSettlement) + `','` + string(account.BusinessMerchantNileFee) + `'
 FROM merchant_nile_settlement_attempt WHERE voucher_id IS NOT NULL
 UNION ALL
 SELECT '` + chainassets.TONTestnet + `',settlement_id,intent_id,voucher_id,'` + string(account.BusinessMerchantTONSettlement) + `','` + string(account.BusinessMerchantTONFee) + `'
 FROM merchant_ton_settlement_attempt WHERE voucher_id IS NOT NULL
), links(kind,ref_id,voucher_id) AS (
 SELECT d.kind,d.ref_id,v.id FROM documents d JOIN ledger_voucher v
   ON v.business_type=d.source AND v.business_id=d.ref_id AND v.action='` + string(account.ActionPost) + `'
 WHERE d.voucher_id=v.id OR (d.kind='` + ReconcilePayment + `' AND d.voucher_id IS NULL)
 UNION
 SELECT '` + ReconcileSettlement + `',s.id,v.id FROM attempts a JOIN merchant_sol_settlement s
   ON s.id=a.settlement_id AND s.network=a.network AND s.submitted_at IS NOT NULL
 JOIN ledger_voucher v ON v.id=a.voucher_id AND v.action='` + string(account.ActionPost) + `'
   AND ((v.business_type=a.success_type AND v.business_id=s.id) OR (v.business_type=a.fee_type AND v.business_id=a.attempt_id))
)`

const signedUSD = `IF(e.side='` + string(account.SideCredit) + `',e.amount,-e.amount)`

// One consistent read covers balances, active holds, documents, postings,
// counts and the requested page, including an empty or past-end page.
const reconciliationSQL = payableLinksSQL + `,
 user_entries AS (
 SELECT e.account_id,SUM(IF(e.balance_part='` + am.BalanceAvailable + `',` + signedUSD + `,0)) available,
   SUM(IF(e.balance_part='` + am.BalanceHeld + `',` + signedUSD + `,0)) held
 FROM ledger_entry e WHERE e.account_id IS NOT NULL AND e.unit='` + am.UnitUSD + `' GROUP BY e.account_id
), active_holds AS (
 SELECT account_id,SUM(amount) held FROM account_hold WHERE status='` + am.HoldHeld + `' GROUP BY account_id
), users AS (
 SELECT a.user_id,a.kind,a.balance,a.held_balance,COALESCE(e.available,0) available,
   COALESCE(e.held,0) held,COALESCE(h.held,0) reserved FROM user_account a
 LEFT JOIN user_entries e ON e.account_id=a.id LEFT JOIN active_holds h ON h.account_id=a.id
 WHERE a.kind IN ('` + am.KindUSD + `','` + am.KindRewardUSD + `')
), postings AS (
 SELECT e.voucher_id,l.kind,l.ref_id,SUM(` + signedUSD + `) posted
 FROM ledger_entry e LEFT JOIN links l ON l.voucher_id=e.voucher_id
 WHERE e.system_code='` + string(account.SystemMerchantPayable) + `' AND e.unit='` + am.UnitUSD + `'
 GROUP BY e.voucher_id,l.kind,l.ref_id
), booked AS (
 SELECT kind,ref_id,SUM(posted) posted FROM postings GROUP BY kind,ref_id
), compared AS (
 SELECT d.*,COALESCE(b.posted,0) posted FROM documents d
 LEFT JOIN booked b ON b.kind=d.kind AND b.ref_id=d.ref_id
), merchant_totals AS (
 SELECT merchant_id,SUM(posted) payable,
 SUM(IF(kind='` + ReconcileSettlement + `',0,reserved)) refund_held,
 SUM(IF(kind='` + ReconcileSettlement + `',reserved,0)) settlement_held
 FROM compared GROUP BY merchant_id
), merchants AS (
 SELECT m.id,COALESCE(p.balance_usd,0) balance,COALESCE(p.refund_held_usd,0) refund,
 COALESCE(p.settlement_held_usd,0) settlement,COALESCE(t.payable,0) payable,
 COALESCE(t.refund_held,0) refund_held,COALESCE(t.settlement_held,0) settlement_held
 FROM merchant_profile m LEFT JOIN merchant_payable p ON p.merchant_id=m.id LEFT JOIN merchant_totals t ON t.merchant_id=m.id
), voucher_totals AS (
 SELECT voucher_id,SUM(IF(side='` + string(account.SideCredit) + `',amount,0)) credits,
 SUM(IF(side='` + string(account.SideDebit) + `',amount,0)) debits
 FROM ledger_entry WHERE unit='` + am.UnitUSD + `' GROUP BY voucher_id
), discrepancies(scope,kind,ref_id,merchant_id,order_no,recorded,expected) AS (
 SELECT '` + ReconcileUser + `',IF(kind='` + am.KindUSD + `','` + ReconcileAvailable + `','` + ReconcileReward + `'),user_id,0,'',balance,available FROM users WHERE balance<>available
 UNION ALL
 SELECT '` + ReconcileUser + `','` + ReconcileHeld + `',user_id,0,'',held_balance,held FROM users WHERE held_balance<>held
 UNION ALL
 SELECT '` + ReconcileUser + `','` + ReconcileHolds + `',user_id,0,'',held_balance,reserved FROM users WHERE held_balance<>reserved
 UNION ALL
 SELECT '` + ReconcileMerchant + `','` + ReconcilePayable + `',id,0,'',balance,payable FROM merchants WHERE balance<>payable
 UNION ALL
 SELECT '` + ReconcileMerchant + `','` + ReconcileRefundHeld + `',id,0,'',refund,refund_held FROM merchants WHERE refund<>refund_held
 UNION ALL
 SELECT '` + ReconcileMerchant + `','` + ReconcileSettlementHeld + `',id,0,'',settlement,settlement_held FROM merchants WHERE settlement<>settlement_held
 UNION ALL
 SELECT '` + ReconcileDocument + `',kind,ref_id,merchant_id,order_no,posted,expected FROM compared WHERE posted<>expected
 UNION ALL
 SELECT '` + ReconcileVoucher + `','` + ReconcileUnassigned + `',voucher_id,0,'',posted,0 FROM postings WHERE kind IS NULL
 UNION ALL
 SELECT '` + ReconcileVoucher + `','` + ReconcileVoucher + `',voucher_id,0,'',credits,debits FROM voucher_totals WHERE credits<>debits
), totals AS (
 SELECT UTC_TIMESTAMP(3) as_of,
 COALESCE((SELECT SUM(balance) FROM users WHERE kind='` + am.KindUSD + `'),0) available_usd,
 COALESCE((SELECT SUM(held_balance) FROM users WHERE kind='` + am.KindUSD + `'),0) held_usd,
 COALESCE((SELECT SUM(balance) FROM users WHERE kind='` + am.KindRewardUSD + `'),0) reward_usd,
 COALESCE((SELECT SUM(balance) FROM merchants),0) payable_usd,
 COALESCE((SELECT SUM(refund) FROM merchants),0) refund_usd,
 COALESCE((SELECT SUM(settlement) FROM merchants),0) settlement_usd,
 COUNT(IF(scope='` + ReconcileUser + `',1,NULL)) user_count,
 COUNT(IF(scope='` + ReconcileMerchant + `',1,NULL)) merchant_count,
 COUNT(IF(scope='` + ReconcileDocument + `',1,NULL)) document_count,
 COUNT(IF(scope='` + ReconcileVoucher + `',1,NULL)) voucher_count FROM discrepancies
), visible AS (
 SELECT * FROM discrepancies WHERE (?='` + ReconcileAll + `' OR scope=?) ORDER BY scope,kind,ref_id LIMIT ? OFFSET ?
)
SELECT totals.*,COALESCE(v.kind,'') kind,COALESCE(v.ref_id,0) ref_id,COALESCE(v.merchant_id,0) merchant_id,
 COALESCE(v.order_no,'') order_no,COALESCE(v.recorded,0) recorded,COALESCE(v.expected,0) expected
 FROM totals LEFT JOIN visible v ON TRUE ORDER BY v.scope,v.kind,v.ref_id`
