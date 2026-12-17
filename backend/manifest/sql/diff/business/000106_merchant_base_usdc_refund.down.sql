ALTER TABLE merchant_base_refund ADD CONSTRAINT ck_base_usdc_refund_rollback CHECK (asset_id='base-sepolia:eth');
ALTER TABLE merchant_base_refund DROP CHECK ck_base_usdc_refund_rollback, DROP CHECK ck_base_refund_terms;
ALTER TABLE merchant_base_refund
  DROP COLUMN usd_per_usdc,
  RENAME COLUMN principal_atoms TO principal_wei,
  DROP COLUMN asset_id;
ALTER TABLE merchant_base_refund ADD CONSTRAINT ck_base_refund_terms CHECK (
  principal_wei>0 AND principal_usd>0 AND fee_cap_wei>=original_cap_wei AND original_cap_wei>0
  AND merchant_wei BETWEEN 0 AND fee_cap_wei AND fee_cap_usd>=0 AND sender<>recipient);
