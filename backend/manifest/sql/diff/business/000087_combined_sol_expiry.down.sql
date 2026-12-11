ALTER TABLE merchant_combined_sol_quote ADD CONSTRAINT combined_expiry_rollback_guard CHECK (expiry_scan_json IS NULL);
ALTER TABLE sol_deposit_order DROP CHECK ck_sol_deposit_execution,
 ADD CONSTRAINT `ck_sol_deposit_execution` CHECK (
   (`execution_state` = 'waiting' AND `tx_signature` IS NULL OR
    `execution_state` = 'review' AND `accepted_at` IS NOT NULL OR
    `execution_state` IN ('signed','submitted','finalized','failed') AND `accepted_at` IS NOT NULL AND `tx_signature` IS NOT NULL)
   AND ((`tx_signature` IS NULL AND `sponsor_policy` = '') OR (`tx_signature` IS NOT NULL AND `sponsor_policy` <> ''))
   AND ((`execution_state` IN ('finalized','failed') AND `finalized_slot` > 0 AND `actual_lamports_fee` > 0)
     OR (`execution_state` NOT IN ('finalized','failed') AND `finalized_slot` = 0 AND `actual_lamports_fee` = 0))
 );
ALTER TABLE merchant_combined_sol_quote DROP CHECK combined_expiry_rollback_guard, DROP COLUMN expiry_scan_json;
