ALTER TABLE `usd_withdrawal`
    DROP CHECK `ck_withdrawal_ton_quote`,
    DROP CHECK `ck_withdrawal_jetton_quote`,
    DROP CHECK `ck_withdrawal_dispatch`,
    ADD COLUMN `ton_actual_funding_nano` DECIMAL(65,0) NULL AFTER `ton_jetton_funding_nano`,
    ADD COLUMN `ton_jetton_evidence` MEDIUMTEXT NULL AFTER `ton_actual_funding_nano`,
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
        `ton_failure_storage_nano` IS NULL AND `ton_actual_recipient_fee_nano` IS NULL AND (`asset_id`='ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e' OR (`ton_receipt_hash`='' AND `ton_recipient_state`='' AND `ton_public_key`='')) AND `ton_recipient_fee_nano` IS NULL)=1),
    ADD CONSTRAINT `ck_withdrawal_jetton_quote` CHECK (IF(`asset_id`='ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e',
        `ton_storage_rule` IN ('a05_ton_usdt_storage_v1','a05_ton_usdt_success_v1') AND `ton_jetton_receipt` IN ('first','existing') AND
        `ton_recipient_state` IN ('active','uninit','nonexist') AND
        ((`ton_public_key`='' AND `ton_recipient_state`='active') OR REGEXP_LIKE(`ton_public_key`,'^[0-9a-f]{64}$','c')) AND
        `estimated_fee_atoms` IS NOT NULL AND `estimated_fee_atoms`>0 AND `ton_jetton_funding_nano` IS NOT NULL AND `ton_jetton_funding_nano`>=0 AND
        `estimated_fee_atoms`+`ton_jetton_funding_nano`<=`fee_atoms` AND `first_receipt_fee_atoms`=0 AND
        `status` IN ('quoted','ready','pending_review','cancelled','rejected','requote','executing','completed') AND `failure_fee_rule`='' AND
        (`status` NOT IN ('executing','completed') OR `ton_storage_rule`='a05_ton_usdt_success_v1') AND
        IF(`status`='completed',`actual_fee_atoms` IS NOT NULL AND `actual_fee_atoms`>0 AND `ton_actual_funding_nano` IS NOT NULL AND `ton_actual_funding_nano`>=0 AND `ton_jetton_evidence` IS NOT NULL AND REGEXP_LIKE(`ton_receipt_hash`,'^[0-9a-f]{64}$','c'), `actual_fee_atoms` IS NULL AND `ton_actual_funding_nano` IS NULL AND `ton_jetton_evidence` IS NULL AND `ton_receipt_hash`=''),
        `ton_storage_rule`='' AND `ton_jetton_receipt`='' AND `ton_jetton_funding_nano` IS NULL AND `ton_actual_funding_nano` IS NULL AND `ton_jetton_evidence` IS NULL)=1),
    ADD CONSTRAINT `ck_withdrawal_dispatch` CHECK (IF(`asset_id` IN ('ton-testnet:ton','ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e'),
        `solana_payout_id` IS NULL AND `base_payout_id` IS NULL AND `tron_payout_id` IS NULL AND
        IF(`status` IN ('executing','completed','failure_review','failed'), `ton_intent_id` IS NOT NULL AND REGEXP_LIKE(`tx_signature`, '^[0-9a-f]{64}$','c'), `ton_intent_id` IS NULL AND `tx_signature`=''),
        `ton_intent_id` IS NULL AND ((`status` IN ('executing','completed','failure_review','failed') AND ((`asset_id` IN ('base-sepolia:eth','base-sepolia:usdc') AND `base_payout_id` IS NOT NULL AND `solana_payout_id` IS NULL AND `tron_payout_id` IS NULL) OR (`asset_id` IN ('tron-nile:trx','tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn') AND `tron_payout_id` IS NOT NULL AND `base_payout_id` IS NULL AND `solana_payout_id` IS NULL) OR (`tron_payout_id` IS NULL AND `asset_id` NOT IN ('tron-nile:trx','tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn','base-sepolia:eth','base-sepolia:usdc') AND `solana_payout_id` IS NOT NULL AND `base_payout_id` IS NULL)) AND `tx_signature` <> '') OR (`status` NOT IN ('executing','completed','failure_review','failed') AND `solana_payout_id` IS NULL AND `base_payout_id` IS NULL AND `tron_payout_id` IS NULL AND `tx_signature` = '')))=1);
