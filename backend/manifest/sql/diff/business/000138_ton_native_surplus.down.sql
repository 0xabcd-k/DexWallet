ALTER TABLE chain_ton_surplus_return ADD CONSTRAINT ck_no_ton_surplus_137 CHECK (event_id IS NULL);
DROP TABLE chain_ton_surplus_attempt;
DROP TABLE chain_ton_surplus_return;
