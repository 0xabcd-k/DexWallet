ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return', 'combined_return_ata', 'combined_base_principal', 'combined_base_return', 'combined_ton_principal'));
ALTER TABLE merchant_ton_fee_quote
  ADD `combined_balance_usd` DECIMAL(20,2) NOT NULL DEFAULT 0,
  ADD `principal_hold_id` BIGINT NULL,
  ADD UNIQUE KEY uk_ton_principal_hold (principal_hold_id),
  ADD CONSTRAINT fk_ton_principal_hold FOREIGN KEY (principal_hold_id) REFERENCES account_hold(id),
  ADD CONSTRAINT ck_ton_combined CHECK (
    (combined_balance_usd=0 AND principal_hold_id IS NULL) OR
    (combined_balance_usd>0 AND ((reserved_at IS NULL AND principal_hold_id IS NULL) OR (reserved_at IS NOT NULL AND principal_hold_id IS NOT NULL))));
ALTER TABLE merchant_order
  ADD `combined_ton_id` BIGINT DEFAULT NULL,
  ADD UNIQUE KEY uk_order_combined_ton (combined_ton_id),
  ADD CONSTRAINT fk_order_combined_ton FOREIGN KEY (combined_ton_id) REFERENCES merchant_ton_fee_quote(id);
