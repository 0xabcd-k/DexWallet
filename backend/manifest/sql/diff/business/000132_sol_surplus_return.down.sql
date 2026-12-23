ALTER TABLE chain_sol_surplus_return ADD CONSTRAINT ck_no_sol_surplus_history CHECK (event_id IS NULL);
DROP TABLE chain_sol_surplus_attempt;
DROP TABLE chain_sol_surplus_return;
