ALTER TABLE `usd_withdrawal`
    DROP CHECK `ck_withdrawal_gas_rate`,
    DROP CHECK `ck_withdrawal_dispatch`,
    DROP CHECK `ck_withdrawal_base_cost`,
    DROP FOREIGN KEY `fk_withdrawal_base_payout`,
    DROP INDEX `uk_withdrawal_base_payout`,
    DROP COLUMN `estimated_fee_atoms`,
    DROP COLUMN `actual_fee_atoms`,
    DROP COLUMN `base_payout_id`,
    MODIFY `net_atoms` DECIMAL(20,0) NOT NULL,
    MODIFY `fee_atoms` DECIMAL(20,0) NOT NULL,
    MODIFY `failure_fee_atoms` DECIMAL(20,0) NULL,
    ADD CONSTRAINT `ck_withdrawal_gas_rate` CHECK ((`asset_id`='solana-devnet:sol' AND `gas_usd_per_coin` IS NULL) OR ((`asset_id`='solana-devnet:usdc' OR REGEXP_LIKE(`asset_id`, '^solana-devnet:usdt:[1-9A-HJ-NP-Za-km-z]{32,44}$', 'c')) AND `gas_usd_per_coin` IS NOT NULL AND `gas_usd_per_coin`>0)),
    ADD CONSTRAINT `ck_withdrawal_dispatch` CHECK ((`status` IN ('executing','completed','failure_review','failed') AND `solana_payout_id` IS NOT NULL AND `tx_signature` <> '') OR (`status` NOT IN ('executing','completed','failure_review','failed') AND `solana_payout_id` IS NULL AND `tx_signature` = ''));
ALTER TABLE `base_payout`
    DROP CHECK `ck_base_payout_auth`,
    DROP CHECK `ck_base_recovery_state`,
    ADD CONSTRAINT `ck_base_payout_auth` CHECK ((`state`='prepared' AND `signed_tx`='' AND `tx_hash`='' AND `attempts`=0) OR (`state` IN ('signed','submitted','confirmed') AND CHAR_LENGTH(`tx_hash`)=66 AND `signed_tx`<>'')),
    ADD CONSTRAINT `ck_base_recovery_state` CHECK (`recovery_state` IN ('ready','running','review','confirmed') AND ((`state`='confirmed')=(`recovery_state`='confirmed')));
