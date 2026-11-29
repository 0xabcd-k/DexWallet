ALTER TABLE `usd_withdrawal` ADD CONSTRAINT `ck_wd51_downgrade` CHECK (`failure_fee_rule`='' AND `failure_evidence` IS NULL);
ALTER TABLE `usd_withdrawal`
    DROP CHECK `ck_wd51_downgrade`,
    DROP CHECK `ck_withdrawal_failure`,
    DROP FOREIGN KEY `fk_withdrawal_failure_reviewer`,
    DROP FOREIGN KEY `fk_withdrawal_fee_hold`,
    DROP CHECK `ck_usd_withdrawal_state`,
    ADD CONSTRAINT `ck_usd_withdrawal_state` CHECK ((`status` = 'quoted' AND `hold_id` IS NULL) OR (`status` IN ('pending_review','ready','rejected','cancelled','requote','executing','completed') AND `hold_id` IS NOT NULL)),
    DROP CHECK `ck_withdrawal_dispatch`,
    ADD CONSTRAINT `ck_withdrawal_dispatch` CHECK ((`status` IN ('executing','completed') AND `solana_payout_id` IS NOT NULL AND `tx_signature` <> '') OR (`status` NOT IN ('executing','completed') AND `solana_payout_id` IS NULL AND `tx_signature` = '')),
    DROP KEY `uk_withdrawal_fee_hold`,
    DROP COLUMN `failure_fee_rule`,
    DROP COLUMN `failure_fee_atoms`,
    DROP COLUMN `failure_slot`,
    DROP COLUMN `failure_evidence`,
    DROP COLUMN `failure_fee_hold_id`,
    DROP COLUMN `failure_decision`,
    DROP COLUMN `failure_reviewer_id`,
    DROP COLUMN `failure_reason`;

ALTER TABLE `solana_payout`
    DROP CHECK `ck_sol_payout_state`,
    ADD CONSTRAINT `ck_sol_payout_state` CHECK ((`state` = 'prepared' AND `signature` = '' AND `attempts` = 0) OR (`state` IN ('signed','submitted','confirmed') AND CHAR_LENGTH(`signature`) BETWEEN 64 AND 88)),
    DROP CHECK `ck_sol_recovery_state`,
    ADD CONSTRAINT `ck_sol_recovery_state` CHECK (`recovery_state` IN ('ready','running','review','confirmed') AND ((`state`='confirmed')=(`recovery_state`='confirmed')));

ALTER TABLE `account_hold`
    DROP CHECK `ck_hold_source`,
    ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment'));
