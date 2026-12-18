ALTER TABLE merchant_ton_refund
 ADD COLUMN principal_usdt_atoms bigint NOT NULL DEFAULT 0 AFTER principal_nano,
 ADD COLUMN usd_per_usdt varchar(80) NOT NULL DEFAULT '' AFTER principal_usdt_atoms,
 ADD COLUMN original_funding_nano bigint NOT NULL DEFAULT 0 AFTER usd_per_usdt,
 ADD COLUMN funding_cap_nano bigint NOT NULL DEFAULT 0 AFTER original_funding_nano,
 ADD COLUMN funding_nano bigint NOT NULL DEFAULT 0 AFTER funding_cap_nano,
 DROP CHECK ck_ton_refund_terms,
 ADD CONSTRAINT ck_ton_refund_amount CHECK (principal_usd>0 AND fee_cap_nano>=original_cap_nano AND original_cap_nano>0
 AND merchant_nano BETWEEN 0 AND fee_cap_nano AND fee_cap_usd>=0 AND sender<>recipient
 AND original_funding_nano>=0 AND funding_cap_nano>=original_funding_nano AND funding_nano BETWEEN 0 AND funding_cap_nano
 AND ((principal_nano>0 AND principal_usdt_atoms=0 AND usd_per_usdt='' AND funding_cap_nano=0)
 OR (principal_nano=0 AND principal_usdt_atoms>0 AND usd_per_usdt<>'')));
ALTER TABLE merchant_ton_refund_attempt
 ADD COLUMN jetton_atoms bigint NOT NULL DEFAULT 0 AFTER budget_nano,
 ADD COLUMN funding_budget_nano bigint NOT NULL DEFAULT 0 AFTER jetton_atoms,
 ADD COLUMN funding_nano bigint DEFAULT NULL AFTER funding_budget_nano,
 ADD CONSTRAINT ck_ton_attempt_asset CHECK (jetton_atoms>=0 AND funding_budget_nano>=0
 AND (funding_nano IS NULL OR funding_nano>=0) AND (jetton_atoms>0 OR (funding_budget_nano=0 AND funding_nano IS NULL)));
ALTER TABLE merchant_ton_refund_fee
 ADD COLUMN previous_funding_nano bigint NOT NULL DEFAULT 0 AFTER cap_nano,
 ADD COLUMN funding_cap_nano bigint NOT NULL DEFAULT 0 AFTER previous_funding_nano,
 DROP CHECK ck_ton_increase_terms,
 ADD CONSTRAINT ck_ton_increase_limits CHECK (cap_nano>=previous_nano AND previous_nano>0 AND cap_usd>=0
 AND previous_funding_nano>=0 AND funding_cap_nano>=previous_funding_nano
 AND (cap_nano>previous_nano OR funding_cap_nano>previous_funding_nano)
 AND ((authorized_at IS NULL AND authorized_by IS NULL) OR (authorized_at IS NOT NULL AND authorized_at<expires_at AND authorized_by IS NOT NULL)));
