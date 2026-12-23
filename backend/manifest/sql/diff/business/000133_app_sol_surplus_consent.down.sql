ALTER TABLE chain_sol_surplus_consent ADD CONSTRAINT ck_no_sol_consent CHECK (accepted_at IS NULL);
DROP TABLE chain_sol_surplus_consent;
