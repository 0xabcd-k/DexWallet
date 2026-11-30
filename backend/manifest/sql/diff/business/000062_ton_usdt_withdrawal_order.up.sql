ALTER TABLE `usd_withdrawal`
    ADD COLUMN `ton_jetton_receipt` VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' AFTER `ton_public_key`,
    ADD COLUMN `ton_jetton_funding_nano` BIGINT NULL AFTER `ton_jetton_receipt`,
    ADD COLUMN `ton_storage_rule` VARCHAR(48) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' AFTER `ton_jetton_funding_nano`,
    DROP CHECK `ck_withdrawal_gas_rate`,
    DROP CHECK `ck_withdrawal_ton_quote`,
    DROP CHECK `ck_withdrawal_base_cost`,
    ADD CONSTRAINT `ck_withdrawal_gas_rate` CHECK ((`asset_id` IN ('solana-devnet:sol','base-sepolia:eth','tron-nile:trx','ton-testnet:ton') AND `gas_usd_per_coin` IS NULL) OR ((`asset_id` IN ('ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e','solana-devnet:usdc','base-sepolia:usdc','tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn') OR REGEXP_LIKE(`asset_id`, '^solana-devnet:usdt:[1-9A-HJ-NP-Za-km-z]{32,44}$', 'c')) AND `gas_usd_per_coin` IS NOT NULL AND `gas_usd_per_coin`>0)),
    ADD CONSTRAINT `ck_withdrawal_ton_quote` CHECK (IF(`asset_id`='ton-testnet:ton',
        `ton_recipient_state` IN ('active','uninit','nonexist') AND
        (`ton_public_key`='' AND `ton_recipient_state`='active' OR REGEXP_LIKE(`ton_public_key`, '^[0-9a-f]{64}$', 'c')) AND
        `ton_recipient_fee_nano` IS NOT NULL AND `ton_recipient_fee_nano` >= 0 AND `ton_recipient_fee_nano` < `net_atoms` AND
        `estimated_fee_atoms` IS NOT NULL AND `estimated_fee_atoms` BETWEEN 0 AND `fee_atoms` AND
        `failure_fee_rule`='a05_ton_native_v1' AND `status` IN ('quoted','ready','pending_review','cancelled','rejected','requote','executing','completed','failure_review','failed') AND
        ((`status`='completed')=(`actual_fee_atoms` IS NOT NULL)) AND (`actual_fee_atoms` IS NULL OR `actual_fee_atoms`>=0) AND
        ((`status`='completed')=(`ton_actual_recipient_fee_nano` IS NOT NULL)) AND (`ton_actual_recipient_fee_nano` IS NULL OR `ton_actual_recipient_fee_nano`>=0) AND
        ((`status` IN ('failure_review','failed'))=(`ton_failure_storage_nano` IS NOT NULL)) AND (`ton_failure_storage_nano` IS NULL OR `ton_failure_storage_nano`>=0) AND
        IF(`status` IN ('completed','failure_review','failed'),REGEXP_LIKE(`ton_receipt_hash`,'^[0-9a-f]{64}$','c'),`ton_receipt_hash`=''),
        `ton_failure_storage_nano` IS NULL AND `ton_actual_recipient_fee_nano` IS NULL AND `ton_receipt_hash`='' AND (`asset_id`='ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e' OR (`ton_recipient_state`='' AND `ton_public_key`='')) AND `ton_recipient_fee_nano` IS NULL)=1),
    ADD CONSTRAINT `ck_withdrawal_base_cost` CHECK (IF(`asset_id` IN ('base-sepolia:eth','base-sepolia:usdc','tron-nile:trx','tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn'), `estimated_fee_atoms` IS NOT NULL AND (`estimated_fee_atoms`>0 OR (`asset_id` IN ('tron-nile:trx','tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn') AND `estimated_fee_atoms`=0)) AND `estimated_fee_atoms`<=`fee_atoms` AND `failure_fee_rule`=CASE `asset_id` WHEN 'base-sepolia:eth' THEN 'a05_base_eth_v1' WHEN 'tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn' THEN 'a05_nile_usdt_v1' WHEN 'tron-nile:trx' THEN 'a05_nile_trx_v1' ELSE 'a05_base_usdc_v1' END AND ((`status`='completed')=(`actual_fee_atoms` IS NOT NULL)) AND (`actual_fee_atoms` IS NULL OR `actual_fee_atoms`>=0), `asset_id` IN ('ton-testnet:ton','ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e') OR (`estimated_fee_atoms` IS NULL AND `actual_fee_atoms` IS NULL))=1),
    ADD CONSTRAINT `ck_withdrawal_jetton_quote` CHECK (IF(`asset_id`='ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e',
        `ton_storage_rule`='a05_ton_usdt_storage_v1' AND `ton_jetton_receipt` IN ('first','existing') AND
        `ton_recipient_state` IN ('active','uninit','nonexist') AND
        ((`ton_public_key`='' AND `ton_recipient_state`='active') OR REGEXP_LIKE(`ton_public_key`,'^[0-9a-f]{64}$','c')) AND
        `estimated_fee_atoms` IS NOT NULL AND `estimated_fee_atoms`>0 AND `ton_jetton_funding_nano` IS NOT NULL AND `ton_jetton_funding_nano`>=0 AND
        `estimated_fee_atoms`+`ton_jetton_funding_nano`<=`fee_atoms` AND `first_receipt_fee_atoms`=0 AND
        `status` IN ('quoted','ready','pending_review','cancelled','rejected') AND `actual_fee_atoms` IS NULL AND `failure_fee_rule`='',
        `ton_storage_rule`='' AND `ton_jetton_receipt`='' AND `ton_jetton_funding_nano` IS NULL)=1);
