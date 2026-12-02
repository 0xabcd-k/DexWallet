ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT ck_hold_source CHECK (business_id > 0 AND business_type IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee'));
ALTER TABLE base_deposit_order
 ADD COLUMN `failure_fee_cap_usd` DECIMAL(36,2) NULL,
 ADD COLUMN `failure_fee_hold_id` BIGINT NULL,
 ADD COLUMN `failure_fee_outcome` VARCHAR(24) NOT NULL DEFAULT '',
 ADD COLUMN `failure_fee_charged_usd` DECIMAL(36,2) NULL,
 ADD COLUMN `failure_fee_review_reason` VARCHAR(512) CHARACTER SET utf8mb4 NOT NULL DEFAULT '',
 ADD COLUMN `failure_fee_settled_at` DATETIME(3) NULL,
 ADD COLUMN fee_broadcast_at DATETIME(3) NULL,
 ADD UNIQUE KEY uk_base_deposit_fee_hold (failure_fee_hold_id);
ALTER TABLE base_deposit_order
 ADD CONSTRAINT fk_base_deposit_gas_hold FOREIGN KEY (failure_fee_hold_id) REFERENCES account_hold(id),
 ADD CONSTRAINT ck_base_deposit_gas_authorization CHECK (
   (failure_fee_cap_usd IS NULL AND failure_fee_hold_id IS NULL AND failure_fee_outcome='') OR
   (failure_fee_cap_usd IS NOT NULL AND accepted_at IS NOT NULL AND failure_fee_cap_usd>=0 AND
    ((failure_fee_cap_usd=0 AND failure_fee_hold_id IS NULL) OR (failure_fee_cap_usd>0 AND failure_fee_hold_id IS NOT NULL)))),
 ADD CONSTRAINT ck_base_deposit_gas_settlement CHECK (
   (failure_fee_outcome='' AND failure_fee_charged_usd IS NULL AND failure_fee_settled_at IS NULL AND failure_fee_review_reason='') OR
   (failure_fee_outcome IN ('covered_on_chain','not_executed','below_cent','ordinary_failure','platform_fault') AND
    failure_fee_charged_usd IS NOT NULL AND failure_fee_settled_at IS NOT NULL AND
    failure_fee_charged_usd BETWEEN 0 AND failure_fee_cap_usd AND (failure_fee_outcome='ordinary_failure' OR failure_fee_charged_usd=0) AND
    ((failure_fee_outcome IN ('ordinary_failure','platform_fault'))=(failure_fee_review_reason<>''))));
