ALTER TABLE merchant_combined_base_quote ADD CONSTRAINT combined_base_rollback_guard CHECK (reserved_at IS NULL);
ALTER TABLE merchant_order DROP FOREIGN KEY fk_order_combined_base, DROP KEY uk_order_combined_base, DROP COLUMN combined_base_id;
DROP TABLE merchant_combined_base_quote;
ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return', 'combined_return_ata'));
