ALTER TABLE merchant_base_refund
  DROP CHECK ck_base_refund_combined_asset,
  ADD CONSTRAINT ck_base_refund_combined CHECK (
    (combined_base_id IS NULL AND balance_usd=0) OR
    (combined_base_id IS NOT NULL AND balance_usd>0 AND asset_id='base-sepolia:eth'));
