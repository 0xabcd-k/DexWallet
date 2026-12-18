ALTER TABLE merchant_ton_refund ADD CONSTRAINT ck_ton_usdt_refund_rollback CHECK (principal_usdt_atoms=0);
ALTER TABLE merchant_ton_refund_fee
 DROP CHECK ck_ton_increase_limits, DROP COLUMN previous_funding_nano, DROP COLUMN funding_cap_nano,
 ADD CONSTRAINT ck_ton_increase_terms CHECK (cap_nano>previous_nano AND previous_nano>0 AND cap_usd>=0 AND
 ((authorized_at IS NULL AND authorized_by IS NULL) OR (authorized_at IS NOT NULL AND authorized_at<expires_at AND authorized_by IS NOT NULL)));
ALTER TABLE merchant_ton_refund_attempt
 DROP CHECK ck_ton_attempt_asset, DROP COLUMN jetton_atoms, DROP COLUMN funding_budget_nano, DROP COLUMN funding_nano;
ALTER TABLE merchant_ton_refund
 DROP CHECK ck_ton_refund_amount, DROP CHECK ck_ton_usdt_refund_rollback, DROP COLUMN principal_usdt_atoms,
 DROP COLUMN usd_per_usdt, DROP COLUMN original_funding_nano, DROP COLUMN funding_cap_nano, DROP COLUMN funding_nano,
 ADD CONSTRAINT ck_ton_refund_terms CHECK (principal_nano>0 AND principal_usd>0 AND fee_cap_nano>=original_cap_nano AND original_cap_nano>0
 AND merchant_nano BETWEEN 0 AND fee_cap_nano AND fee_cap_usd>=0 AND sender<>recipient);
