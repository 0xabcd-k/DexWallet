ALTER TABLE `account_hold`
    DROP CHECK `ck_hold_source`,
    ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee'));

ALTER TABLE `solana_payout`
    DROP CHECK `ck_sol_payout_state`,
    ADD CONSTRAINT `ck_sol_payout_state` CHECK ((`state` = 'prepared' AND `signature` = '' AND `attempts` = 0) OR (`state` IN ('signed','submitted','confirmed','failed') AND CHAR_LENGTH(`signature`) BETWEEN 64 AND 88)),
    DROP CHECK `ck_sol_recovery_state`,
    ADD CONSTRAINT `ck_sol_recovery_state` CHECK (`recovery_state` IN ('ready','running','review','confirmed','failed') AND ((`state`='confirmed')=(`recovery_state`='confirmed')) AND ((`state`='failed')=(`recovery_state`='failed')));

ALTER TABLE `usd_withdrawal`
    ADD COLUMN `failure_fee_rule` VARCHAR(48) NOT NULL DEFAULT '' AFTER `tx_signature`,
    ADD COLUMN `failure_fee_atoms` DECIMAL(20,0) NULL AFTER `failure_fee_rule`,
    ADD COLUMN `failure_slot` BIGINT NULL AFTER `failure_fee_atoms`,
    ADD COLUMN `failure_evidence` MEDIUMTEXT NULL AFTER `failure_slot`,
    ADD COLUMN `failure_fee_hold_id` BIGINT NULL AFTER `failure_evidence`,
    ADD COLUMN `failure_decision` VARCHAR(24) NOT NULL DEFAULT '' AFTER `failure_fee_hold_id`,
    ADD COLUMN `failure_reviewer_id` BIGINT NULL AFTER `failure_decision`,
    ADD COLUMN `failure_reason` VARCHAR(512) NOT NULL DEFAULT '' AFTER `failure_reviewer_id`,
    ADD UNIQUE KEY `uk_withdrawal_fee_hold` (`failure_fee_hold_id`),
    DROP CHECK `ck_usd_withdrawal_state`,
    ADD CONSTRAINT `ck_usd_withdrawal_state` CHECK ((`status` = 'quoted' AND `hold_id` IS NULL) OR (`status` IN ('pending_review','ready','rejected','cancelled','requote','executing','completed','failure_review','failed') AND `hold_id` IS NOT NULL)),
    DROP CHECK `ck_withdrawal_dispatch`,
    ADD CONSTRAINT `ck_withdrawal_dispatch` CHECK ((`status` IN ('executing','completed','failure_review','failed') AND `solana_payout_id` IS NOT NULL AND `tx_signature` <> '') OR (`status` NOT IN ('executing','completed','failure_review','failed') AND `solana_payout_id` IS NULL AND `tx_signature` = '')),
    ADD CONSTRAINT `fk_withdrawal_fee_hold` FOREIGN KEY (`failure_fee_hold_id`) REFERENCES `account_hold` (`id`),
    ADD CONSTRAINT `fk_withdrawal_failure_reviewer` FOREIGN KEY (`failure_reviewer_id`) REFERENCES `admin_user` (`id`),
    ADD CONSTRAINT `ck_withdrawal_failure` CHECK (IF(`status` IN ('failure_review','failed'), `failure_fee_atoms` IS NOT NULL AND `failure_fee_atoms` >= 0 AND `failure_slot` IS NOT NULL AND `failure_slot` > 0 AND `failure_evidence` IS NOT NULL, `failure_fee_atoms` IS NULL AND `failure_slot` IS NULL AND `failure_evidence` IS NULL AND `failure_fee_hold_id` IS NULL) AND (`status` <> 'failure_review' OR `failure_fee_hold_id` IS NOT NULL) AND ((`status`='failed') = (`failure_decision` IN ('no_charge','ordinary_failure','platform_fault'))));
