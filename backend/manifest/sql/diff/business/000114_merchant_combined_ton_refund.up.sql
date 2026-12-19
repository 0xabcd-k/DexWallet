ALTER TABLE merchant_ton_refund
  ADD COLUMN combined_ton_id bigint DEFAULT NULL AFTER order_id,
  ADD COLUMN balance_usd decimal(20,2) NOT NULL DEFAULT 0 AFTER combined_ton_id,
  ADD CONSTRAINT fk_ton_refund_combined FOREIGN KEY (combined_ton_id) REFERENCES merchant_ton_fee_quote(id),
  ADD CONSTRAINT ck_ton_refund_combined CHECK (
    (combined_ton_id IS NULL AND balance_usd=0) OR
    (combined_ton_id IS NOT NULL AND balance_usd>0 AND principal_nano>0 AND principal_usdt_atoms=0));
