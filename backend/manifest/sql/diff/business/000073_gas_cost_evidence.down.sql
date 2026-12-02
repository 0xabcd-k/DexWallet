ALTER TABLE base_payout ADD CONSTRAINT base_return_fee_rollback_guard CHECK (merchant_return_fee_wei IS NULL);
ALTER TABLE base_payout DROP CHECK base_return_fee_rollback_guard;
ALTER TABLE deposit_quote_confirmation ADD CONSTRAINT ton_storage_rollback_guard CHECK (JSON_EXTRACT(snapshot_json,'$.TON.SeparatePlatformStorage') IS NULL);
ALTER TABLE deposit_quote_confirmation DROP CHECK ton_storage_rollback_guard;
ALTER TABLE ton_deposit_order DROP CHECK ck_ton_deposit_platform_storage, DROP COLUMN platform_storage_nano;
ALTER TABLE base_payout DROP CHECK ck_base_return_fee, DROP COLUMN merchant_return_fee_wei;
