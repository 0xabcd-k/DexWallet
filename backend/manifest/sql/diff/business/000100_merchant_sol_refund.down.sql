ALTER TABLE merchant_sol_refund ADD CONSTRAINT ck_sol_refund_rollback CHECK (state='quoted');
DROP TABLE merchant_sol_refund;
