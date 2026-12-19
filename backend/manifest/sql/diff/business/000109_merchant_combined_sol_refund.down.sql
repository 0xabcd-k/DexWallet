ALTER TABLE merchant_sol_refund ADD CONSTRAINT ck_sol_combined_refund_rollback CHECK (combined_attempt_id IS NULL);
ALTER TABLE merchant_sol_refund
  DROP CHECK ck_sol_combined_refund_rollback, DROP CHECK ck_sol_refund_combined,
  DROP FOREIGN KEY fk_sol_refund_combined, DROP COLUMN balance_usd, DROP COLUMN combined_attempt_id;
