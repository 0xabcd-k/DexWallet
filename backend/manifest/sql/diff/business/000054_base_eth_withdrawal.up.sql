ALTER TABLE `usd_withdrawal`
    DROP CHECK `ck_withdrawal_gas_rate`,
    DROP CHECK `ck_withdrawal_dispatch`,
    MODIFY `net_atoms` DECIMAL(65,0) NOT NULL,
    MODIFY `fee_atoms` DECIMAL(65,0) NOT NULL,
    MODIFY `failure_fee_atoms` DECIMAL(65,0) NULL,
    ADD `estimated_fee_atoms` DECIMAL(65,0) NULL,
    ADD `actual_fee_atoms` DECIMAL(65,0) NULL,
    ADD `base_payout_id` BIGINT NULL,
    ADD UNIQUE KEY `uk_withdrawal_base_payout` (`base_payout_id`),
    ADD CONSTRAINT `ck_withdrawal_gas_rate` CHECK ((`asset_id` IN ('solana-devnet:sol','base-sepolia:eth') AND `gas_usd_per_coin` IS NULL) OR ((`asset_id`='solana-devnet:usdc' OR REGEXP_LIKE(`asset_id`, '^solana-devnet:usdt:[1-9A-HJ-NP-Za-km-z]{32,44}$', 'c')) AND `gas_usd_per_coin` IS NOT NULL AND `gas_usd_per_coin`>0)),
    ADD CONSTRAINT `ck_withdrawal_dispatch` CHECK ((`status` IN ('executing','completed','failure_review','failed') AND ((`asset_id`='base-sepolia:eth' AND `base_payout_id` IS NOT NULL AND `solana_payout_id` IS NULL) OR (`asset_id`<>'base-sepolia:eth' AND `solana_payout_id` IS NOT NULL AND `base_payout_id` IS NULL)) AND `tx_signature` <> '') OR (`status` NOT IN ('executing','completed','failure_review','failed') AND `solana_payout_id` IS NULL AND `base_payout_id` IS NULL AND `tx_signature` = '')),
    ADD CONSTRAINT `fk_withdrawal_base_payout` FOREIGN KEY (`base_payout_id`) REFERENCES `base_payout` (`id`),
    ADD CONSTRAINT `ck_withdrawal_base_cost` CHECK (IF(`asset_id`='base-sepolia:eth', `estimated_fee_atoms` IS NOT NULL AND `estimated_fee_atoms`>0 AND `estimated_fee_atoms`<=`fee_atoms` AND `failure_fee_rule`='a05_base_eth_v1' AND ((`status`='completed')=(`actual_fee_atoms` IS NOT NULL)) AND (`actual_fee_atoms` IS NULL OR `actual_fee_atoms`>=0), `estimated_fee_atoms` IS NULL AND `actual_fee_atoms` IS NULL)=1);
ALTER TABLE `base_payout`
    DROP CHECK `ck_base_payout_auth`,
    DROP CHECK `ck_base_recovery_state`,
    ADD CONSTRAINT `ck_base_payout_auth` CHECK ((`state`='prepared' AND `signed_tx`='' AND `tx_hash`='' AND `attempts`=0) OR (`state` IN ('signed','submitted','confirmed','failed') AND CHAR_LENGTH(`tx_hash`)=66 AND `signed_tx`<>'')),
    ADD CONSTRAINT `ck_base_recovery_state` CHECK (`recovery_state` IN ('ready','running','review','confirmed','failed') AND ((`state`='confirmed')=(`recovery_state`='confirmed')) AND ((`state`='failed')=(`recovery_state`='failed')));
