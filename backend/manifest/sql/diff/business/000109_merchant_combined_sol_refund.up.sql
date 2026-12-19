ALTER TABLE merchant_sol_refund
  ADD COLUMN combined_attempt_id bigint DEFAULT NULL AFTER order_id,
  ADD COLUMN balance_usd decimal(20,2) NOT NULL DEFAULT 0 AFTER combined_attempt_id,
  ADD CONSTRAINT fk_sol_refund_combined FOREIGN KEY (combined_attempt_id) REFERENCES merchant_combined_sol_quote(id),
  ADD CONSTRAINT ck_sol_refund_combined CHECK (
    (combined_attempt_id IS NULL AND balance_usd=0) OR
    (combined_attempt_id IS NOT NULL AND balance_usd>0 AND asset_id='solana-devnet:sol'));
