-- Dropping a pending proposal would also invalidate its signed terms.
ALTER TABLE chain_sol_supplement ADD CONSTRAINT ck_no_sol_supplement CHECK (request_id IS NULL);
DROP TABLE chain_sol_supplement;
