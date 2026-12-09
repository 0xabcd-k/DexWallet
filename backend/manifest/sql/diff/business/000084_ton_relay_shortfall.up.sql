ALTER TABLE ton_deposit_order ADD COLUMN failure_platform_shortfall TINYINT NULL,
  ADD CONSTRAINT ck_ton_relay_shortfall CHECK (failure_platform_shortfall IS NULL OR
    (failure_platform_shortfall IN (0,1) AND execution_failed=1 AND actual_fee_nano IS NOT NULL AND platform_storage_nano IS NOT NULL AND receive_hash IS NULL
     AND (failure_platform_shortfall=0 OR failure_fee_outcome IN ('','platform_fault'))));
