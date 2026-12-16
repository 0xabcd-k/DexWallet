ALTER TABLE merchant_sol_refund_fee ADD CONSTRAINT ck_sol_fee_rollback CHECK (authorized_at IS NULL);
DROP TABLE merchant_sol_refund_fee;
