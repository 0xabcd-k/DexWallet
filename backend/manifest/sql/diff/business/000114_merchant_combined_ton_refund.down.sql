ALTER TABLE merchant_ton_refund ADD CONSTRAINT ck_ton_combined_refund_rollback CHECK (combined_ton_id IS NULL);
ALTER TABLE merchant_ton_refund
  DROP CHECK ck_ton_combined_refund_rollback, DROP CHECK ck_ton_refund_combined,
  DROP FOREIGN KEY fk_ton_refund_combined, DROP COLUMN balance_usd, DROP COLUMN combined_ton_id;
