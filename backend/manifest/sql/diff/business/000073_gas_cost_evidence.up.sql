ALTER TABLE ton_deposit_order ADD COLUMN platform_storage_nano BIGINT NULL AFTER actual_fee_nano,
 ADD CONSTRAINT ck_ton_deposit_platform_storage CHECK (platform_storage_nano IS NULL OR (actual_fee_nano IS NOT NULL AND platform_storage_nano >= 0 AND platform_storage_nano <= actual_fee_nano - COALESCE(jetton_sender_fee_nano,0)));
ALTER TABLE base_payout ADD COLUMN merchant_return_fee_wei VARCHAR(78) NULL AFTER transfer_log_index,
 ADD CONSTRAINT ck_base_return_fee CHECK (merchant_return_fee_wei IS NULL OR (request_key LIKE 'merchant-change:%' AND state IN ('confirmed','failed') AND REGEXP_LIKE(merchant_return_fee_wei,'^(0|[1-9][0-9]{0,77})$')));
