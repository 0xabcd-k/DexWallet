ALTER TABLE merchant_ton_change_failure ADD CONSTRAINT ck_ton_change_history_rollback CHECK (body_hash IS NULL);
DROP TABLE merchant_ton_change_failure;
ALTER TABLE merchant_ton_change DROP CHECK ck_ton_change_retry, DROP COLUMN failure_state, DROP COLUMN used_failure_nano;
