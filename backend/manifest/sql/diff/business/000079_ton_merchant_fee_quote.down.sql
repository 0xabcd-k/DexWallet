ALTER TABLE merchant_ton_fee_quote ADD CONSTRAINT ton_merchant_fee_rollback_guard CHECK (reserved_at IS NULL);
ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT ck_hold_source CHECK (business_id > 0 AND business_type IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee'));
DROP TABLE merchant_ton_fee_quote;
