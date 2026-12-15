ALTER TABLE merchant_ton_fee_quote ADD CONSTRAINT ck_ton_return_rollback CHECK (return_event_id IS NULL);
ALTER TABLE merchant_ton_fee_quote
  DROP FOREIGN KEY fk_ton_return_event, DROP FOREIGN KEY fk_ton_return_origin,
  DROP KEY uk_ton_return_event, DROP CHECK ck_ton_return, DROP CHECK ck_ton_return_rollback,
  DROP COLUMN return_event_id, DROP COLUMN return_origin_id, DROP COLUMN return_reason;
ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return', 'combined_return_ata', 'combined_base_principal', 'combined_base_return', 'combined_ton_principal'));
