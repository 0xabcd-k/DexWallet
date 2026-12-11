ALTER TABLE merchant_combined_sol_return ADD CONSTRAINT combined_return_rollback_guard CHECK (eligibility='');
ALTER TABLE solana_receive_candidate ADD CONSTRAINT combined_collect_rollback_guard CHECK (combined_collector IS NULL);
ALTER TABLE solana_receive_candidate DROP CHECK combined_collect_rollback_guard, DROP CHECK ck_sol_receive_target, DROP INDEX uk_sol_receive_combined_tx, DROP COLUMN combined_collector, MODIFY request_id BIGINT NOT NULL;
DROP TABLE merchant_combined_sol_collector;
DROP TABLE merchant_combined_sol_return;
ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure'));
