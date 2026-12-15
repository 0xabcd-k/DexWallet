ALTER TABLE merchant_ton_fee_quote ADD CONSTRAINT combined_ton_rollback_guard CHECK (combined_balance_usd=0);
ALTER TABLE merchant_order DROP FOREIGN KEY fk_order_combined_ton, DROP KEY uk_order_combined_ton, DROP COLUMN combined_ton_id;
ALTER TABLE merchant_ton_fee_quote
  DROP FOREIGN KEY fk_ton_principal_hold, DROP KEY uk_ton_principal_hold,
  DROP CHECK ck_ton_combined, DROP CHECK combined_ton_rollback_guard,
  DROP COLUMN principal_hold_id, DROP COLUMN combined_balance_usd;
ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return', 'combined_return_ata', 'combined_base_principal', 'combined_base_return'));
