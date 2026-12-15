ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return', 'combined_return_ata', 'combined_base_principal', 'combined_base_return', 'combined_ton_principal', 'combined_ton_return'));
ALTER TABLE merchant_ton_fee_quote
  ADD COLUMN `return_event_id` BIGINT NULL,
  ADD COLUMN `return_origin_id` BIGINT NULL,
  ADD COLUMN `return_reason` VARCHAR(512) CHARACTER SET utf8mb4 NULL,
  ADD UNIQUE KEY uk_ton_return_event (return_event_id),
  ADD CONSTRAINT fk_ton_return_event FOREIGN KEY (return_event_id) REFERENCES chain_transfer_event(id),
  ADD CONSTRAINT fk_ton_return_origin FOREIGN KEY (return_origin_id) REFERENCES merchant_ton_fee_quote(id),
  ADD CONSTRAINT ck_ton_return CHECK (
    (return_event_id IS NULL AND return_origin_id IS NULL AND return_reason IS NULL) OR
    (return_event_id IS NOT NULL AND return_origin_id IS NOT NULL AND return_reason IS NOT NULL AND return_reason<>'' AND
     change_due_nano IS NOT NULL AND change_due_nano>0 AND change_due_usdt IS NULL AND combined_balance_usd=0 AND
     active_slot IS NULL AND failure_hold_id IS NULL AND released_at IS NULL AND (reserved_at IS NULL OR accepted_at IS NOT NULL)));
