ALTER TABLE merchant_sol_settlement ADD CONSTRAINT ck_sol_settlement_rollback CHECK (state='quoted');
DROP TABLE merchant_sol_settlement;
ALTER TABLE merchant_payable DROP CHECK ck_merchant_settlement_held, DROP COLUMN settlement_held_usd;
