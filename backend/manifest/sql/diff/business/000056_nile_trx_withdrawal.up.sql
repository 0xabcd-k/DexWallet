ALTER TABLE `tron_payout`
    DROP CHECK `ck_tron_payout_auth`,
    DROP CHECK `ck_tron_recovery_state`,
    ADD CONSTRAINT `ck_tron_payout_auth` CHECK ((`state`='prepared' AND `signature`='' AND `attempts`=0) OR (`state` IN ('signed','submitted','confirmed','failed') AND CHAR_LENGTH(`signature`)=130)),
    ADD CONSTRAINT `ck_tron_recovery_state` CHECK (`recovery_state` IN ('ready','running','review','confirmed','failed') AND ((`state`='confirmed')=(`recovery_state`='confirmed')) AND ((`state`='failed')=(`recovery_state`='failed')));
ALTER TABLE `usd_withdrawal`
    DROP CHECK `ck_withdrawal_gas_rate`,
    DROP CHECK `ck_withdrawal_dispatch`,
    DROP CHECK `ck_withdrawal_base_cost`,
    ADD COLUMN `tron_payout_id` BIGINT NULL AFTER `base_payout_id`,
    ADD UNIQUE KEY `uk_withdrawal_tron_payout` (`tron_payout_id`),
    ADD CONSTRAINT `fk_withdrawal_tron_payout` FOREIGN KEY (`tron_payout_id`) REFERENCES `tron_payout` (`id`),
    ADD CONSTRAINT `ck_withdrawal_gas_rate` CHECK ((`asset_id` IN ('solana-devnet:sol','base-sepolia:eth','tron-nile:trx') AND `gas_usd_per_coin` IS NULL) OR ((`asset_id` IN ('solana-devnet:usdc','base-sepolia:usdc') OR REGEXP_LIKE(`asset_id`, '^solana-devnet:usdt:[1-9A-HJ-NP-Za-km-z]{32,44}$', 'c')) AND `gas_usd_per_coin` IS NOT NULL AND `gas_usd_per_coin`>0)),
    ADD CONSTRAINT `ck_withdrawal_dispatch` CHECK ((`status` IN ('executing','completed','failure_review','failed') AND ((`asset_id` IN ('base-sepolia:eth','base-sepolia:usdc') AND `base_payout_id` IS NOT NULL AND `solana_payout_id` IS NULL AND `tron_payout_id` IS NULL) OR (`asset_id`='tron-nile:trx' AND `tron_payout_id` IS NOT NULL AND `base_payout_id` IS NULL AND `solana_payout_id` IS NULL) OR (`tron_payout_id` IS NULL AND `asset_id` NOT IN ('tron-nile:trx','base-sepolia:eth','base-sepolia:usdc') AND `solana_payout_id` IS NOT NULL AND `base_payout_id` IS NULL)) AND `tx_signature` <> '') OR (`status` NOT IN ('executing','completed','failure_review','failed') AND `solana_payout_id` IS NULL AND `base_payout_id` IS NULL AND `tron_payout_id` IS NULL AND `tx_signature` = '')),
    ADD CONSTRAINT `ck_withdrawal_base_cost` CHECK (IF(`asset_id` IN ('base-sepolia:eth','base-sepolia:usdc','tron-nile:trx'), `estimated_fee_atoms` IS NOT NULL AND (`estimated_fee_atoms`>0 OR (`asset_id`='tron-nile:trx' AND `estimated_fee_atoms`=0)) AND `estimated_fee_atoms`<=`fee_atoms` AND `failure_fee_rule`=CASE `asset_id` WHEN 'base-sepolia:eth' THEN 'a05_base_eth_v1' WHEN 'tron-nile:trx' THEN 'a05_nile_trx_v1' ELSE 'a05_base_usdc_v1' END AND ((`status`='completed')=(`actual_fee_atoms` IS NOT NULL)) AND (`actual_fee_atoms` IS NULL OR `actual_fee_atoms`>=0), `estimated_fee_atoms` IS NULL AND `actual_fee_atoms` IS NULL)=1);
