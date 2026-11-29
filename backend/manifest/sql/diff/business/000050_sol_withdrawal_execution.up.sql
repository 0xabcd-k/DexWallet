ALTER TABLE `usd_withdrawal`
    DROP CHECK `ck_usd_withdrawal_state`,
    ADD COLUMN `solana_payout_id` BIGINT NULL AFTER `hold_id`,
    ADD COLUMN `tx_signature` VARCHAR(88) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' AFTER `solana_payout_id`,
    ADD UNIQUE KEY `uk_withdrawal_payout` (`solana_payout_id`),
    ADD CONSTRAINT `ck_usd_withdrawal_state` CHECK ((`status` = 'quoted' AND `hold_id` IS NULL) OR (`status` IN ('pending_review','ready','rejected','cancelled','requote','executing','completed') AND `hold_id` IS NOT NULL)),
    ADD CONSTRAINT `fk_withdrawal_sol_payout` FOREIGN KEY (`solana_payout_id`) REFERENCES `solana_payout` (`id`),
    ADD CONSTRAINT `ck_withdrawal_dispatch` CHECK ((`status` IN ('executing','completed') AND `solana_payout_id` IS NOT NULL AND `tx_signature` <> '') OR (`status` NOT IN ('executing','completed') AND `solana_payout_id` IS NULL AND `tx_signature` = ''));
