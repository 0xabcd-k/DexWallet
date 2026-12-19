ALTER TABLE merchant_base_refund ADD CONSTRAINT ck_base_combined_refund_rollback CHECK (combined_base_id IS NULL);
ALTER TABLE merchant_base_refund
  DROP CHECK ck_base_combined_refund_rollback, DROP CHECK ck_base_refund_combined,
  DROP FOREIGN KEY fk_base_refund_combined, DROP COLUMN balance_usd, DROP COLUMN combined_base_id;
