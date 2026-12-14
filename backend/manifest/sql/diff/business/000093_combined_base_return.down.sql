ALTER TABLE merchant_combined_base_return ADD CONSTRAINT base_return_rollback_guard CHECK (event_id IS NULL);
ALTER TABLE base_receive_candidate DROP FOREIGN KEY fk_base_candidate_quote, DROP CHECK ck_base_candidate_owner, MODIFY request_id BIGINT NOT NULL, DROP COLUMN combined_quote_idx;
DROP TABLE merchant_combined_base_return;
ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT ck_hold_source CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return', 'combined_return_ata', 'combined_base_principal'));
