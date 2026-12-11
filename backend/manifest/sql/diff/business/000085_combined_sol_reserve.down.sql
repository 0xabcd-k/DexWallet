ALTER TABLE merchant_combined_sol_quote ADD CONSTRAINT combined_sol_rollback_guard CHECK (reserved_at IS NULL);
ALTER TABLE merchant_order DROP FOREIGN KEY fk_order_combined_sol, DROP KEY uk_order_combined_sol, DROP COLUMN combined_attempt_id;
DROP TABLE merchant_combined_sol_quote;
ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change'));
