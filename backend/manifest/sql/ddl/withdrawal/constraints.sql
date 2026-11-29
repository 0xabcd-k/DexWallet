ALTER TABLE `usd_withdrawal`
    ADD CONSTRAINT `ck_withdrawal_gas_rate` CHECK ((`asset_id`='solana-devnet:sol' AND `gas_usd_per_coin` IS NULL) OR ((`asset_id`='solana-devnet:usdc' OR REGEXP_LIKE(`asset_id`, '^solana-devnet:usdt:[1-9A-HJ-NP-Za-km-z]{32,44}$', 'c')) AND `gas_usd_per_coin` IS NOT NULL AND `gas_usd_per_coin`>0)),
    ADD CONSTRAINT `fk_usd_withdrawal_user` FOREIGN KEY (`user_id`) REFERENCES `user` (`id`),
    ADD CONSTRAINT `fk_usd_withdrawal_hold` FOREIGN KEY (`hold_id`) REFERENCES `account_hold` (`id`),
    ADD CONSTRAINT `fk_usd_withdrawal_reviewer` FOREIGN KEY (`reviewer_id`) REFERENCES `admin_user` (`id`),
    ADD CONSTRAINT `ck_usd_withdrawal_amount` CHECK (`total_usd` > 0 AND `total_usd` = TRUNCATE(`total_usd`, 2) AND `usd_per_coin` > 0 AND `net_atoms` > 0 AND `fee_atoms` > 0),
    ADD CONSTRAINT `ck_usd_withdrawal_state` CHECK ((`status` = 'quoted' AND `hold_id` IS NULL) OR (`status` IN ('pending_review','ready','rejected','cancelled','requote','executing','completed','failure_review','failed') AND `hold_id` IS NOT NULL)),
    ADD CONSTRAINT `fk_withdrawal_sol_payout` FOREIGN KEY (`solana_payout_id`) REFERENCES `solana_payout` (`id`),
    ADD CONSTRAINT `ck_withdrawal_dispatch` CHECK ((`status` IN ('executing','completed','failure_review','failed') AND `solana_payout_id` IS NOT NULL AND `tx_signature` <> '') OR (`status` NOT IN ('executing','completed','failure_review','failed') AND `solana_payout_id` IS NULL AND `tx_signature` = '')),
    ADD CONSTRAINT `fk_withdrawal_fee_hold` FOREIGN KEY (`failure_fee_hold_id`) REFERENCES `account_hold` (`id`),
    ADD CONSTRAINT `fk_withdrawal_failure_reviewer` FOREIGN KEY (`failure_reviewer_id`) REFERENCES `admin_user` (`id`),
    ADD CONSTRAINT `ck_withdrawal_failure` CHECK (IF(`status` IN ('failure_review','failed'), `failure_fee_atoms` IS NOT NULL AND `failure_fee_atoms` >= 0 AND `failure_slot` IS NOT NULL AND `failure_slot` > 0 AND `failure_evidence` IS NOT NULL, `failure_fee_atoms` IS NULL AND `failure_slot` IS NULL AND `failure_evidence` IS NULL AND `failure_fee_hold_id` IS NULL) AND (`status` <> 'failure_review' OR `failure_fee_hold_id` IS NOT NULL) AND ((`status`='failed') = (`failure_decision` IN ('no_charge','ordinary_failure','platform_fault'))));
