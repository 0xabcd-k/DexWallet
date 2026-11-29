ALTER TABLE `usd_withdrawal`
    DROP FOREIGN KEY `fk_withdrawal_sol_payout`,
    DROP CHECK `ck_withdrawal_dispatch`,
    DROP CHECK `ck_usd_withdrawal_state`,
    DROP KEY `uk_withdrawal_payout`,
    DROP COLUMN `solana_payout_id`,
    DROP COLUMN `tx_signature`,
    ADD CONSTRAINT `ck_usd_withdrawal_state` CHECK ((`status` = 'quoted' AND `hold_id` IS NULL) OR (`status` IN ('pending_review','ready','rejected','cancelled') AND `hold_id` IS NOT NULL));
