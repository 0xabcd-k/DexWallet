ALTER TABLE `usd_withdrawal`
    ADD CONSTRAINT `ck_wd_ton_rollback` CHECK (`asset_id` <> 'ton-testnet:ton');
ALTER TABLE `usd_withdrawal`
    DROP CHECK `ck_wd_ton_rollback`,
    DROP CHECK `ck_withdrawal_ton_quote`,
    DROP CHECK `ck_withdrawal_gas_rate`,
    DROP CHECK `ck_withdrawal_base_cost`,
    DROP COLUMN `ton_recipient_state`,
    DROP COLUMN `ton_public_key`,
    DROP COLUMN `ton_recipient_fee_nano`,
    ADD CONSTRAINT `ck_withdrawal_gas_rate` CHECK ((`asset_id` IN ('solana-devnet:sol','base-sepolia:eth','tron-nile:trx') AND `gas_usd_per_coin` IS NULL) OR ((`asset_id` IN ('solana-devnet:usdc','base-sepolia:usdc','tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn') OR REGEXP_LIKE(`asset_id`, '^solana-devnet:usdt:[1-9A-HJ-NP-Za-km-z]{32,44}$', 'c')) AND `gas_usd_per_coin` IS NOT NULL AND `gas_usd_per_coin`>0)),
    ADD CONSTRAINT `ck_withdrawal_base_cost` CHECK (IF(`asset_id` IN ('base-sepolia:eth','base-sepolia:usdc','tron-nile:trx','tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn'), `estimated_fee_atoms` IS NOT NULL AND (`estimated_fee_atoms`>0 OR (`asset_id` IN ('tron-nile:trx','tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn') AND `estimated_fee_atoms`=0)) AND `estimated_fee_atoms`<=`fee_atoms` AND `failure_fee_rule`=CASE `asset_id` WHEN 'base-sepolia:eth' THEN 'a05_base_eth_v1' WHEN 'tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn' THEN 'a05_nile_usdt_v1' WHEN 'tron-nile:trx' THEN 'a05_nile_trx_v1' ELSE 'a05_base_usdc_v1' END AND ((`status`='completed')=(`actual_fee_atoms` IS NOT NULL)) AND (`actual_fee_atoms` IS NULL OR `actual_fee_atoms`>=0), `estimated_fee_atoms` IS NULL AND `actual_fee_atoms` IS NULL)=1);
