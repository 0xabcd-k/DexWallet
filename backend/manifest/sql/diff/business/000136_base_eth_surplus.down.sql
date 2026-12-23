ALTER TABLE chain_base_surplus_return ADD CONSTRAINT ck_no_base_surplus_135 CHECK (event_id IS NULL);
DROP TABLE chain_base_surplus_attempt;
DROP TABLE chain_base_surplus_return;
