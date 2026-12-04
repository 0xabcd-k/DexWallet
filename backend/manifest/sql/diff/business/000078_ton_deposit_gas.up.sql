ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT ck_hold_source CHECK (business_id > 0 AND business_type IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee'));
ALTER TABLE ton_deposit_order
 ADD COLUMN `failure_fee_cap_usd` DECIMAL(36,2) NULL,
 ADD COLUMN `failure_fee_hold_id` BIGINT NULL,
 ADD COLUMN `failure_fee_outcome` VARCHAR(24) NOT NULL DEFAULT '',
 ADD COLUMN `failure_fee_charged_usd` DECIMAL(36,2) NULL,
 ADD COLUMN `failure_fee_review_reason` VARCHAR(512) CHARACTER SET utf8mb4 NOT NULL DEFAULT '',
 ADD COLUMN `failure_fee_settled_at` DATETIME(3) NULL,
 ADD COLUMN fee_broadcast_at DATETIME(3) NULL,
 ADD COLUMN failure_audit_seqno BIGINT NULL,
 ADD COLUMN failure_audit_shard CHAR(44) NULL,
 ADD UNIQUE KEY uk_ton_deposit_fee_hold (failure_fee_hold_id);
ALTER TABLE ton_deposit_order
 DROP CHECK ck_ton_deposit_state,
 DROP CHECK ck_ton_deposit_failure,
 DROP CHECK ck_ton_deposit_dispatch,
 ADD CONSTRAINT `ck_ton_deposit_state` CHECK (`state` IN ('accepted','signed','credited','review','failed')),
 ADD CONSTRAINT `ck_ton_deposit_failure` CHECK (execution_failed=0 OR (execution_failed=1 AND state IN ('review','failed') AND dispatch_hash IS NOT NULL)),
 ADD CONSTRAINT `ck_ton_deposit_dispatch` CHECK ((`platform_signature` IS NULL AND `dispatch_hash` IS NULL AND `state` IN ('accepted','review')) OR (`platform_signature` IS NOT NULL AND `dispatch_hash` IS NOT NULL AND `state` IN ('signed','review','credited','failed')));
ALTER TABLE ton_deposit_order
 ADD CONSTRAINT fk_ton_deposit_gas_hold FOREIGN KEY (failure_fee_hold_id) REFERENCES account_hold(id),
 ADD CONSTRAINT ck_ton_deposit_gas_authorization CHECK (
   (failure_fee_cap_usd IS NULL AND failure_fee_hold_id IS NULL AND failure_fee_outcome='') OR
   (failure_fee_cap_usd IS NOT NULL AND accepted_at IS NOT NULL AND failure_fee_cap_usd>=0 AND
    ((failure_fee_cap_usd=0 AND failure_fee_hold_id IS NULL) OR (failure_fee_cap_usd>0 AND failure_fee_hold_id IS NOT NULL)))),
 ADD CONSTRAINT ck_ton_deposit_gas_settlement CHECK (
   (failure_fee_outcome='' AND failure_fee_charged_usd IS NULL AND failure_fee_settled_at IS NULL AND failure_fee_review_reason='') OR
   (failure_fee_outcome IN ('covered_on_chain','not_executed','below_cent','ordinary_failure','platform_fault') AND
    failure_fee_cap_usd IS NOT NULL AND failure_fee_charged_usd IS NOT NULL AND failure_fee_settled_at IS NOT NULL AND
    failure_fee_charged_usd BETWEEN 0 AND failure_fee_cap_usd AND (failure_fee_outcome='ordinary_failure' OR failure_fee_charged_usd=0) AND
    ((failure_fee_outcome IN ('ordinary_failure','platform_fault'))=(failure_fee_review_reason<>'')))),
 ADD CONSTRAINT ck_ton_deposit_failure_audit CHECK (
   (failure_audit_seqno IS NULL AND failure_audit_shard IS NULL AND state <> 'failed') OR
   (failure_audit_seqno IS NOT NULL AND failure_audit_seqno > 0 AND failure_audit_shard IS NOT NULL AND state = 'failed'
    AND execution_failed = 1 AND receive_hash IS NULL AND actual_fee_nano IS NOT NULL AND platform_storage_nano IS NOT NULL AND failure_fee_cap_usd IS NOT NULL));
