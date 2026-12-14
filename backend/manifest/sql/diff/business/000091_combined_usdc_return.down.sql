ALTER TABLE merchant_combined_sol_return ADD CONSTRAINT return_funding_guard CHECK (funding_cap_lamports=0 AND funding_hold_id IS NULL);
ALTER TABLE merchant_combined_sol_return DROP CHECK return_funding_guard, DROP CHECK ck_return_funding,
 DROP FOREIGN KEY fk_return_funding_hold, DROP KEY uk_combined_return_funding,
 DROP COLUMN charged_funding_usd, DROP COLUMN funding_hold_id, DROP COLUMN funding_cap_usd, DROP COLUMN funding_cap_lamports;
ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return'));
