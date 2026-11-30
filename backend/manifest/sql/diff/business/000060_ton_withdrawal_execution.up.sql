ALTER TABLE `usd_withdrawal`
    DROP CHECK `ck_withdrawal_ton_quote`,
    DROP CHECK `ck_withdrawal_base_cost`,
    DROP CHECK `ck_withdrawal_dispatch`,
    ADD COLUMN `ton_intent_id` BIGINT NULL AFTER `tx_signature`,
    ADD COLUMN `ton_receipt_hash` VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' AFTER `ton_intent_id`,
    ADD COLUMN `ton_actual_recipient_fee_nano` DECIMAL(65,0) NULL AFTER `ton_receipt_hash`,
    ADD UNIQUE KEY `uk_withdrawal_ton_intent` (`ton_intent_id`),
    ADD CONSTRAINT `fk_withdrawal_ton_intent` FOREIGN KEY (`ton_intent_id`) REFERENCES `chain_send_intent` (`id`),
    ADD CONSTRAINT `ck_withdrawal_ton_quote` CHECK (IF(`asset_id`='ton-testnet:ton',
        `ton_recipient_state` IN ('active','uninit','nonexist') AND
        (`ton_public_key`='' AND `ton_recipient_state`='active' OR REGEXP_LIKE(`ton_public_key`, '^[0-9a-f]{64}$', 'c')) AND
        `ton_recipient_fee_nano` IS NOT NULL AND `ton_recipient_fee_nano` >= 0 AND `ton_recipient_fee_nano` < `net_atoms` AND
        `estimated_fee_atoms` IS NOT NULL AND `estimated_fee_atoms` BETWEEN 0 AND `fee_atoms` AND
        `failure_fee_rule`='a05_ton_native_v1' AND `status` IN ('quoted','ready','pending_review','cancelled','rejected','requote','executing','completed') AND
        ((`status`='completed')=(`actual_fee_atoms` IS NOT NULL)) AND (`actual_fee_atoms` IS NULL OR `actual_fee_atoms`>=0) AND
        ((`status`='completed')=(`ton_actual_recipient_fee_nano` IS NOT NULL)) AND (`ton_actual_recipient_fee_nano` IS NULL OR `ton_actual_recipient_fee_nano`>=0) AND
        IF(`status`='completed',REGEXP_LIKE(`ton_receipt_hash`,'^[0-9a-f]{64}$','c'),`ton_receipt_hash`=''),
        `ton_actual_recipient_fee_nano` IS NULL AND `ton_receipt_hash`='' AND `ton_recipient_state`='' AND `ton_public_key`='' AND `ton_recipient_fee_nano` IS NULL)=1),
    ADD CONSTRAINT `ck_withdrawal_base_cost` CHECK (IF(`asset_id` IN ('base-sepolia:eth','base-sepolia:usdc','tron-nile:trx','tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn'), `estimated_fee_atoms` IS NOT NULL AND (`estimated_fee_atoms`>0 OR (`asset_id` IN ('tron-nile:trx','tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn') AND `estimated_fee_atoms`=0)) AND `estimated_fee_atoms`<=`fee_atoms` AND `failure_fee_rule`=CASE `asset_id` WHEN 'base-sepolia:eth' THEN 'a05_base_eth_v1' WHEN 'tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn' THEN 'a05_nile_usdt_v1' WHEN 'tron-nile:trx' THEN 'a05_nile_trx_v1' ELSE 'a05_base_usdc_v1' END AND ((`status`='completed')=(`actual_fee_atoms` IS NOT NULL)) AND (`actual_fee_atoms` IS NULL OR `actual_fee_atoms`>=0), `asset_id`='ton-testnet:ton' OR (`estimated_fee_atoms` IS NULL AND `actual_fee_atoms` IS NULL))=1),
    ADD CONSTRAINT `ck_withdrawal_dispatch` CHECK (IF(`asset_id`='ton-testnet:ton',
        `solana_payout_id` IS NULL AND `base_payout_id` IS NULL AND `tron_payout_id` IS NULL AND
        IF(`status` IN ('executing','completed'), `ton_intent_id` IS NOT NULL AND REGEXP_LIKE(`tx_signature`, '^[0-9a-f]{64}$','c'), `ton_intent_id` IS NULL AND `tx_signature`=''),
        `ton_intent_id` IS NULL AND ((`status` IN ('executing','completed','failure_review','failed') AND ((`asset_id` IN ('base-sepolia:eth','base-sepolia:usdc') AND `base_payout_id` IS NOT NULL AND `solana_payout_id` IS NULL AND `tron_payout_id` IS NULL) OR (`asset_id` IN ('tron-nile:trx','tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn') AND `tron_payout_id` IS NOT NULL AND `base_payout_id` IS NULL AND `solana_payout_id` IS NULL) OR (`tron_payout_id` IS NULL AND `asset_id` NOT IN ('tron-nile:trx','tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn','base-sepolia:eth','base-sepolia:usdc') AND `solana_payout_id` IS NOT NULL AND `base_payout_id` IS NULL)) AND `tx_signature` <> '') OR (`status` NOT IN ('executing','completed','failure_review','failed') AND `solana_payout_id` IS NULL AND `base_payout_id` IS NULL AND `tron_payout_id` IS NULL AND `tx_signature` = '')))=1);
