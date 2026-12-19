ALTER TABLE merchant_base_refund
  ADD COLUMN combined_base_id bigint DEFAULT NULL AFTER order_id,
  ADD COLUMN balance_usd decimal(20,2) NOT NULL DEFAULT 0 AFTER combined_base_id,
  ADD CONSTRAINT fk_base_refund_combined FOREIGN KEY (combined_base_id) REFERENCES merchant_combined_base_quote(id),
  ADD CONSTRAINT ck_base_refund_combined CHECK (
    (combined_base_id IS NULL AND balance_usd=0) OR
    (combined_base_id IS NOT NULL AND balance_usd>0 AND asset_id='base-sepolia:eth'));
