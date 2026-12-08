ALTER TABLE merchant_ton_change ADD CONSTRAINT ck_jetton_return_rollback CHECK (sent_jetton_atoms IS NULL);
ALTER TABLE merchant_ton_change DROP CHECK ck_jetton_return_rollback, DROP CHECK ck_ton_change_jetton, DROP COLUMN funding_nano, DROP COLUMN sent_jetton_atoms;
