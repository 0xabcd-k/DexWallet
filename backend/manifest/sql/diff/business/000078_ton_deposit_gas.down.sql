ALTER TABLE deposit_quote_confirmation ADD CONSTRAINT ton_deposit_gas_rollback_guard CHECK (JSON_EXTRACT(snapshot_json,'$.TONFailureFeeCapUSD') IS NULL);
ALTER TABLE deposit_quote_confirmation DROP CHECK ton_deposit_gas_rollback_guard;
ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT ck_hold_source CHECK (business_id > 0 AND business_type IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee'));
ALTER TABLE ton_deposit_order DROP FOREIGN KEY fk_ton_deposit_gas_hold, DROP CHECK ck_ton_deposit_gas_authorization, DROP CHECK ck_ton_deposit_gas_settlement, DROP INDEX uk_ton_deposit_fee_hold,
 DROP CHECK ck_ton_deposit_failure_audit, DROP COLUMN failure_audit_seqno, DROP COLUMN failure_audit_shard, DROP COLUMN fee_broadcast_at, DROP COLUMN failure_fee_cap_usd, DROP COLUMN failure_fee_hold_id, DROP COLUMN failure_fee_outcome, DROP COLUMN failure_fee_charged_usd, DROP COLUMN failure_fee_review_reason, DROP COLUMN failure_fee_settled_at;
ALTER TABLE ton_deposit_order
 DROP CHECK ck_ton_deposit_state,
 DROP CHECK ck_ton_deposit_failure,
 DROP CHECK ck_ton_deposit_dispatch,
 ADD CONSTRAINT `ck_ton_deposit_state` CHECK (`state` IN ('accepted','signed','credited','review')),
 ADD CONSTRAINT `ck_ton_deposit_failure` CHECK (execution_failed=0 OR (execution_failed=1 AND state='review' AND dispatch_hash IS NOT NULL)),
 ADD CONSTRAINT `ck_ton_deposit_dispatch` CHECK ((`platform_signature` IS NULL AND `dispatch_hash` IS NULL AND `state` IN ('accepted','review')) OR (`platform_signature` IS NOT NULL AND `dispatch_hash` IS NOT NULL AND `state` IN ('signed','review','credited')));
