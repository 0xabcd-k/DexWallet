package backoffice

import (
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
)

// Every rail uses the same source columns. Keep amounts as strings or DECIMAL,
// including 18-place transfers and fees too large for an int64.
type creditRail struct {
	network, table, signature, final, facts, merchantJoin, merchantFields string
	principal                                                             account.BusinessType
}

var creditRails = []creditRail{
	{chainassets.SolanaDevnet, "sol_deposit_order", "o.tx_signature", "o.execution_state='" + deposit.SolFinalized + "'",
		`o.asset_id,o.order_idx,o.user_signature,o.actual_lamports_fee fee_atoms,o.actual_funding_lamports funding,
    0 storage_nano,0 sender_paid,o.finalized_slot>0 verified`,
		`LEFT JOIN merchant_order m ON m.sol_quote_idx=o.quote_idx
     LEFT JOIN merchant_combined_sol_quote c ON c.id=m.combined_attempt_id AND c.order_id=m.id AND c.quote_idx=o.quote_idx AND c.payer_id=m.sol_payer_id`,
		`m.sol_payer_id,m.combined_attempt_id,c.balance_usd,c.principal_hold_id`, account.BusinessCombinedSolPrincipal},
	{chainassets.BaseSepolia, "base_deposit_order", "o.tx_hash", "o.state='" + deposit.BaseCredited + "'",
		`o.asset_id,'' order_idx,'' user_signature,o.actual_fee_wei fee_atoms,0 funding,0 storage_nano,0 sender_paid,o.finalized_height>0 verified`,
		`LEFT JOIN merchant_order m ON m.base_quote_idx=o.quote_idx
     LEFT JOIN merchant_base_payment b ON b.order_id=m.id AND b.quote_idx=o.quote_idx
     LEFT JOIN merchant_combined_base_quote c ON c.id=m.combined_base_id AND c.order_id=m.id AND c.quote_idx=o.quote_idx AND c.payer_id=b.payer_id`,
		`b.payer_id,m.combined_base_id,c.balance_usd,c.principal_hold_id`, account.BusinessCombinedBasePrincipal},
	{chainassets.TRONNile, "tron_deposit_order", "o.tx_id", "o.state='" + deposit.TronCredited + "'",
		`o.asset_id,'' order_idx,'' user_signature,COALESCE(o.actual_fee_sun,-1) fee_atoms,0 funding,0 storage_nano,0 sender_paid,COALESCE(o.finalized_height,0)>0 verified`,
		`LEFT JOIN merchant_order m ON FALSE`, `NULL,NULL,NULL,NULL`, ""},
	{chainassets.TONTestnet, "ton_deposit_order", "o.receive_hash", "o.state='" + deposit.TonCredited + "'",
		`IF(o.jetton_sender_fee_nano IS NULL,'` + chainassets.TONTestnetNative + `','` + chainassets.TONDepositTestUSDT + `') asset_id,
     '' order_idx,'' user_signature,COALESCE(o.actual_fee_nano,-1) fee_atoms,0 funding,COALESCE(o.platform_storage_nano,0) storage_nano,
     COALESCE(o.jetton_sender_fee_nano,0) sender_paid,o.execution_failed=0 verified`,
		`LEFT JOIN merchant_order m ON m.ton_quote_idx=o.quote_idx
     LEFT JOIN merchant_ton_fee_quote c ON c.order_id=m.id AND c.quote_idx=o.quote_idx AND (m.combined_ton_id IS NULL OR m.combined_ton_id=c.id)`,
		`c.payer_id,m.combined_ton_id,c.combined_balance_usd,c.principal_hold_id`, account.BusinessCombinedTONPrincipal},
}

// This list contains only internal action constants, never request parameters.
func (r creditRail) depositActions() string {
	var names []string
	for _, a := range deposit.CreditActions(r.network) {
		names = append(names, string(a))
	}
	return "('" + strings.Join(names, "','") + "')"
}

// Read the source and all independent matches, without joining a multi-event
// transaction to individual ledger entries (which would multiply amounts).
func (r creditRail) ordersSQL() string {
	return `WITH legs(id,quote_idx,linked,recorded,signature,finalized,asset_id,order_idx,user_signature,fee_atoms,funding,storage_nano,sender_paid,verified,
       order_id,merchant_id,order_no,order_state,order_amount,order_payer,combined_id,balance_usd,principal_hold) AS (
      SELECT o.id,o.quote_idx,o.credit_voucher_id,o.credited_usd,` + r.signature + "," + r.final + "," + r.facts + `,
       m.id,m.merchant_id,m.order_no,m.state,m.amount_usd,` + r.merchantFields + `
      FROM ` + r.table + ` o ` + r.merchantJoin + `
      WHERE o.id<=? AND (` + r.final + ` OR o.credit_voucher_id IS NOT NULL OR o.credited_usd IS NOT NULL
       OR EXISTS (SELECT 1 FROM ledger_voucher v WHERE v.business_type='` + string(account.BusinessDeposit) + `' AND v.business_id=o.id AND v.action IN ` + r.depositActions() + `)
       OR (m.state='` + OrderPaid + `' AND NOT EXISTS (SELECT 1 FROM merchant_balance_payment bp WHERE bp.id=m.id)))
      ORDER BY o.id DESC LIMIT ?
    )
    SELECT l.id,l.quote_idx,COALESCE(l.linked,0) linked,l.recorded,COALESCE(l.signature,'') signature,l.finalized,l.asset_id,l.order_idx,l.user_signature,
      l.fee_atoms,l.funding,l.storage_nano,l.sender_paid,l.verified,
      COALESCE(q.user_id,0) payer,COALESCE(q.snapshot_json,'') snapshot,
      COALESCE(l.order_id,0) order_id,COALESCE(l.merchant_id,0) merchant_id,COALESCE(l.order_no,'') order_no,
      COALESCE(l.order_state,'') order_state,COALESCE(l.order_amount,0) order_amount,COALESCE(l.order_payer,0) order_payer,
      COALESCE(l.combined_id,0) combined_id,COALESCE(l.balance_usd,0) balance_usd,
      EXISTS(SELECT 1 FROM account_hold h
       JOIN user_account u ON u.id=h.account_id AND u.user_id=q.user_id AND u.kind='` + am.KindUSD + `'
       JOIN ledger_voucher hv ON hv.id=h.resolved_voucher_id AND hv.original_voucher_id=h.hold_voucher_id
          AND hv.business_type=h.business_type AND hv.business_id=h.business_id AND hv.action='` + string(account.ActionConsume) + `'
       JOIN ledger_entry de ON de.voucher_id=hv.id AND de.account_id=u.id AND de.balance_part='` + am.BalanceHeld + `'
          AND de.side='` + string(account.SideDebit) + `' AND de.unit='` + am.UnitUSD + `' AND de.amount=h.amount
       JOIN ledger_entry cr ON cr.voucher_id=hv.id AND cr.system_code='` + string(account.SystemUSDClearing) + `'
          AND cr.side='` + string(account.SideCredit) + `' AND cr.unit=de.unit AND cr.amount=de.amount
       WHERE h.id=l.principal_hold AND h.business_id=l.combined_id AND h.business_type='` + string(r.principal) + `'
          AND h.status='` + am.HoldConsumed + `' AND h.amount=l.balance_usd AND (SELECT COUNT(*) FROM ledger_entry WHERE voucher_id=hv.id)=2) consumed,
      (EXISTS(SELECT 1 FROM sol_deposit_order WHERE credit_voucher_id=l.linked)
        + EXISTS(SELECT 1 FROM base_deposit_order WHERE credit_voucher_id=l.linked)
        + EXISTS(SELECT 1 FROM tron_deposit_order WHERE credit_voucher_id=l.linked)
        + EXISTS(SELECT 1 FROM ton_deposit_order WHERE credit_voucher_id=l.linked))>1 shared,
      x.id IS NOT NULL observed,
      COALESCE((SELECT JSON_ARRAYAGG(JSON_OBJECT('asset',e.asset_id,'decimals',e.decimals,'atoms',CAST(e.amount_atoms AS CHAR),
         'sender',e.source_owner,'recipient',e.recipient_owner,'assigned',
         IF(rr.id IS NOT NULL OR z.event_id IS NOT NULL OR p.request_id IS NOT NULL,1,0)))
        FROM chain_transfer_event e LEFT JOIN chain_receive_request rr ON rr.matched_event_id=e.id
        LEFT JOIN chain_receipt_surplus z ON z.event_id=e.id
        LEFT JOIN chain_receipt_supplement p ON p.second_event_id=e.id AND p.confirmed_at IS NOT NULL
        WHERE e.transaction_id=x.id),'[]') events
    FROM legs l LEFT JOIN deposit_quote_confirmation q ON q.quote_idx=l.quote_idx
    LEFT JOIN chain_observed_transaction x ON x.network=? AND x.signature=l.signature
    ORDER BY l.id DESC`
}

const usdCreditEntries = `SELECT v.business_id,v.business_type,v.action,v.id voucher_id,COALESCE(e.id,0) entry_id,COALESCE(e.unit,'') unit,
    COALESCE(e.side,'') side,COALESCE(e.amount,0) amount,COALESCE(e.system_code,'') system_code,COALESCE(e.balance_part,'') balance_part,
    COALESCE(e.account_id,0) account_id,COALESCE(u.user_id,0) user_id,COALESCE(u.kind,'') kind
    FROM ledger_voucher v LEFT JOIN ledger_entry e ON e.voucher_id=v.id LEFT JOIN user_account u ON u.id=e.account_id `

// Pure balance payments have their own reconciliation. A paid merchant order
// with a chain quote must have its dedicated receipt even if both voucher links
// have been lost.
const missingMerchantReceipts = `SELECT m.id, m.merchant_id,m.order_no,m.amount_usd,
   COALESCE(m.sol_quote_idx,m.base_quote_idx,m.ton_quote_idx) quote_idx,
   CASE WHEN m.sol_quote_idx IS NOT NULL THEN '` + chainassets.SolanaDevnet + `'
        WHEN m.base_quote_idx IS NOT NULL THEN '` + chainassets.BaseSepolia + `' ELSE '` + chainassets.TONTestnet + `' END network
 FROM merchant_order m
 LEFT JOIN sol_deposit_order s ON s.quote_idx=m.sol_quote_idx
 LEFT JOIN base_deposit_order b ON b.quote_idx=m.base_quote_idx
 LEFT JOIN ton_deposit_order t ON t.quote_idx=m.ton_quote_idx
 LEFT JOIN merchant_balance_payment p ON p.id=m.id
 WHERE m.id<=? AND m.state='` + OrderPaid + `' AND p.id IS NULL AND s.id IS NULL AND b.id IS NULL AND t.id IS NULL
   AND COALESCE(m.sol_quote_idx,m.base_quote_idx,m.ton_quote_idx) IS NOT NULL
 ORDER BY m.id DESC LIMIT ?`
