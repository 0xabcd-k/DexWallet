ALTER TABLE `usd_withdrawal`
    ADD CONSTRAINT `fk_usd_withdrawal_user` FOREIGN KEY (`user_id`) REFERENCES `user` (`id`),
    ADD CONSTRAINT `fk_usd_withdrawal_hold` FOREIGN KEY (`hold_id`) REFERENCES `account_hold` (`id`),
    ADD CONSTRAINT `fk_usd_withdrawal_reviewer` FOREIGN KEY (`reviewer_id`) REFERENCES `admin_user` (`id`),
    ADD CONSTRAINT `ck_usd_withdrawal_amount` CHECK (`total_usd` > 0 AND `total_usd` = TRUNCATE(`total_usd`, 2) AND `usd_per_coin` > 0 AND `net_atoms` > 0 AND `fee_atoms` > 0),
    ADD CONSTRAINT `ck_usd_withdrawal_state` CHECK ((`status` = 'quoted' AND `hold_id` IS NULL) OR (`status` IN ('pending_review','ready','rejected','cancelled','requote','executing','completed') AND `hold_id` IS NOT NULL)),
    ADD CONSTRAINT `fk_withdrawal_sol_payout` FOREIGN KEY (`solana_payout_id`) REFERENCES `solana_payout` (`id`),
    ADD CONSTRAINT `ck_withdrawal_dispatch` CHECK ((`status` IN ('executing','completed') AND `solana_payout_id` IS NOT NULL AND `tx_signature` <> '') OR (`status` NOT IN ('executing','completed') AND `solana_payout_id` IS NULL AND `tx_signature` = ''));
