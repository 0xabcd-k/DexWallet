ALTER TABLE ton_deposit_order ADD CONSTRAINT ck_ton_relay_shortfall_rollback CHECK (failure_platform_shortfall IS NULL);
ALTER TABLE ton_deposit_order DROP CHECK ck_ton_relay_shortfall_rollback, DROP CHECK ck_ton_relay_shortfall, DROP COLUMN failure_platform_shortfall;
