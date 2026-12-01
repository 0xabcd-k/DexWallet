ALTER TABLE deposit_quote_confirmation ADD CONSTRAINT merchant_base_rollback_guard CHECK (JSON_EXTRACT(snapshot_json,'$.MerchantOrderIdx') IS NULL OR snapshot_json->>'$.AssetID'<>'base-sepolia:usdc');
ALTER TABLE deposit_quote_confirmation DROP CHECK merchant_base_rollback_guard;
DROP TABLE merchant_base_nonce, merchant_base_payment;
ALTER TABLE merchant_order DROP INDEX uk_order_base_quote, DROP COLUMN base_quote_idx;
ALTER TABLE base_deposit_order DROP CHECK ck_base_deposit_wire,
 ADD CONSTRAINT `ck_base_deposit_wire` CHECK ((`tx_hash` IS NULL AND `sponsor_nonce` IS NULL AND `signed_wire`='' AND `state` IN ('accepted','review'))
   OR (`tx_hash` IS NOT NULL AND `sponsor_nonce` IS NOT NULL AND `signed_wire`<>'' AND `state` IN ('signed','review','credited')));
