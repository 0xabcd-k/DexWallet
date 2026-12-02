ALTER TABLE deposit_quote_confirmation ADD CONSTRAINT sol_gas_quote_rollback_guard CHECK (JSON_EXTRACT(snapshot_json,'$.SolFailureFeeCapUSD') IS NULL);
ALTER TABLE deposit_quote_confirmation DROP CHECK sol_gas_quote_rollback_guard;
ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT ck_hold_source CHECK (business_id > 0 AND business_type IN ('withdrawal', 'payment', 'withdrawal_fee'));
ALTER TABLE sol_deposit_order DROP FOREIGN KEY fk_sol_gas_hold, DROP CHECK ck_sol_gas_authorization, DROP CHECK ck_sol_gas_settlement, DROP INDEX uk_sol_fee_hold,
 DROP COLUMN failure_fee_cap_usd, DROP COLUMN failure_fee_hold_id, DROP COLUMN failure_fee_outcome, DROP COLUMN failure_fee_charged_usd, DROP COLUMN failure_fee_review_reason, DROP COLUMN failure_fee_settled_at;
