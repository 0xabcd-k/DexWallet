ALTER TABLE deposit_quote_confirmation ADD CONSTRAINT base_deposit_gas_rollback_guard CHECK (JSON_EXTRACT(snapshot_json,'$.BaseFailureFeeCapUSD') IS NULL);
ALTER TABLE deposit_quote_confirmation DROP CHECK base_deposit_gas_rollback_guard;
ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT ck_hold_source CHECK (business_id > 0 AND business_type IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee'));
ALTER TABLE base_deposit_order DROP FOREIGN KEY fk_base_deposit_gas_hold, DROP CHECK ck_base_deposit_gas_authorization, DROP CHECK ck_base_deposit_gas_settlement, DROP INDEX uk_base_deposit_fee_hold,
 DROP COLUMN fee_broadcast_at, DROP COLUMN failure_fee_cap_usd, DROP COLUMN failure_fee_hold_id, DROP COLUMN failure_fee_outcome, DROP COLUMN failure_fee_charged_usd, DROP COLUMN failure_fee_review_reason, DROP COLUMN failure_fee_settled_at;
