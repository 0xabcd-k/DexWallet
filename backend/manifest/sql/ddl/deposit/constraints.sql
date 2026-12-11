ALTER TABLE `deposit_quote_confirmation`
 ADD CONSTRAINT `fk_deposit_quote_user` FOREIGN KEY (`user_id`) REFERENCES `user` (`id`),
 ADD CONSTRAINT `ck_deposit_quote_window` CHECK (`confirmed_at` < `quote_expires_at`);

ALTER TABLE `sol_deposit_order`
 ADD CONSTRAINT `fk_sol_deposit_quote` FOREIGN KEY (`quote_idx`) REFERENCES `deposit_quote_confirmation` (`quote_idx`),
 ADD CONSTRAINT `ck_sol_deposit_height` CHECK (`last_valid_height` > 0),
 ADD CONSTRAINT `ck_sol_deposit_signature` CHECK ((`user_signature` = '' AND `accepted_at` IS NULL) OR (`user_signature` <> '' AND `accepted_at` IS NOT NULL));

ALTER TABLE `sol_deposit_order`
 ADD CONSTRAINT `ck_sol_deposit_execution` CHECK (
   (`execution_state` = 'waiting' AND `tx_signature` IS NULL OR
    `execution_state` = 'review' AND `accepted_at` IS NOT NULL OR
    `execution_state` IN ('signed','submitted','finalized','failed','expired_unpaid') AND `accepted_at` IS NOT NULL AND `tx_signature` IS NOT NULL)
   AND ((`tx_signature` IS NULL AND `sponsor_policy` = '') OR (`tx_signature` IS NOT NULL AND `sponsor_policy` <> ''))
   AND ((`execution_state` IN ('finalized','failed') AND `finalized_slot` > 0 AND `actual_lamports_fee` > 0)
     OR (`execution_state` NOT IN ('finalized','failed') AND `finalized_slot` = 0 AND `actual_lamports_fee` = 0))
 );

ALTER TABLE `sol_deposit_order`
 ADD CONSTRAINT `fk_sol_credit_voucher` FOREIGN KEY (`credit_voucher_id`) REFERENCES `ledger_voucher` (`id`),
 ADD CONSTRAINT `ck_sol_deposit_credit` CHECK (
   (`credit_voucher_id` IS NULL AND `credited_usd` IS NULL AND `credited_at` IS NULL)
   OR (`execution_state`='finalized' AND `credit_voucher_id` IS NOT NULL AND `credited_usd` IS NOT NULL
       AND `credited_usd` > 0 AND `credited_usd` = TRUNCATE(`credited_usd`,2) AND `credited_at` IS NOT NULL)
 );

ALTER TABLE `sol_deposit_order`
 ADD CONSTRAINT `ck_sol_deposit_spl_asset` CHECK (`asset_id` IN ('solana-devnet:sol','solana-devnet:usdc') OR
   (LEFT(`asset_id`,19)='solana-devnet:usdt:' AND CHAR_LENGTH(`asset_id`) BETWEEN 51 AND 63)),
 ADD CONSTRAINT `ck_sol_deposit_spl_funding` CHECK (`actual_funding_lamports`=0 OR
   (`asset_id`<>'solana-devnet:sol' AND `execution_state`='finalized' AND `actual_funding_lamports`>0));

ALTER TABLE `base_deposit_order`
 ADD CONSTRAINT `ck_base_deposit_asset` CHECK (`asset_id` IN ('base-sepolia:usdc','base-sepolia:eth')),
 ADD CONSTRAINT `fk_base_deposit_quote` FOREIGN KEY (`quote_idx`) REFERENCES `deposit_quote_confirmation` (`quote_idx`),
 ADD CONSTRAINT `fk_base_deposit_voucher` FOREIGN KEY (`credit_voucher_id`) REFERENCES `ledger_voucher` (`id`),
 ADD CONSTRAINT `ck_base_deposit_wire` CHECK ((`tx_hash` IS NULL AND `sponsor_nonce` IS NULL AND `signed_wire`='' AND `state` IN ('accepted','review'))
   OR (`tx_hash` IS NOT NULL AND `sponsor_nonce` IS NOT NULL AND `signed_wire`<>'' AND `state` IN ('signed','review','credited'))
   OR (`state`='failed' AND `asset_id` IN ('base-sepolia:usdc','base-sepolia:eth') AND (
       (`finalized_height`=0 AND `actual_fee_wei`='0' AND `sponsor_nonce` IS NULL
        AND ((`tx_hash` IS NULL AND `signed_wire`='') OR (`tx_hash` IS NOT NULL AND `signed_wire`<>'')))
       OR (`finalized_height`>0 AND `actual_fee_wei`<>'' AND `sponsor_nonce` IS NOT NULL AND `tx_hash` IS NOT NULL AND `signed_wire`<>'')))),
 ADD CONSTRAINT `ck_base_deposit_credit` CHECK ((`credit_voucher_id` IS NULL AND `credited_usd` IS NULL AND `state`<>'credited')
   OR (`state`='credited' AND `credit_voucher_id` IS NOT NULL AND `credited_usd` IS NOT NULL AND `credited_usd`>0 AND `finalized_height`>0 AND `actual_fee_wei`<>''));

ALTER TABLE `tron_deposit_order`
 ADD CONSTRAINT `ck_tron_deposit_asset` CHECK (`asset_id` IN ('tron-nile:trx','tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn')),
 ADD CONSTRAINT `ck_tron_deposit_energy` CHECK ((`actual_energy` IS NULL OR `actual_energy`>=0) AND (`state`<>'credited' OR (`asset_id`='tron-nile:trx' AND COALESCE(`actual_energy`,0)=0) OR (`asset_id`<>'tron-nile:trx' AND `actual_energy` IS NOT NULL AND `actual_energy`>0))),
 ADD CONSTRAINT `fk_tron_deposit_quote` FOREIGN KEY (`quote_idx`) REFERENCES `deposit_quote_confirmation` (`quote_idx`),
 ADD CONSTRAINT `fk_tron_deposit_voucher` FOREIGN KEY (`credit_voucher_id`) REFERENCES `ledger_voucher` (`id`),
 ADD CONSTRAINT `ck_tron_deposit_state` CHECK (`state` IN ('signed','review','credited')),
 ADD CONSTRAINT `ck_tron_deposit_credit` CHECK ((`state`='credited' AND `credit_voucher_id` IS NOT NULL AND `credited_usd` IS NOT NULL AND `credited_usd`>0 AND `actual_fee_sun` IS NOT NULL AND `actual_fee_sun`=0 AND `actual_bandwidth` IS NOT NULL AND `actual_bandwidth`>0 AND `finalized_height` IS NOT NULL AND `finalized_height`>0)
    OR (`state`<>'credited' AND `credit_voucher_id` IS NULL AND `credited_usd` IS NULL));

ALTER TABLE `ton_deposit_order`
 ADD CONSTRAINT `fk_ton_deposit_quote` FOREIGN KEY (`quote_idx`) REFERENCES `deposit_quote_confirmation` (`quote_idx`),
 ADD CONSTRAINT `fk_ton_deposit_voucher` FOREIGN KEY (`credit_voucher_id`) REFERENCES `ledger_voucher` (`id`),
 ADD CONSTRAINT `ck_ton_deposit_state` CHECK (`state` IN ('accepted','signed','credited','review','failed')),
 ADD CONSTRAINT `ck_ton_deposit_failure` CHECK (execution_failed=0 OR (execution_failed=1 AND state IN ('review','failed') AND dispatch_hash IS NOT NULL)),
 ADD CONSTRAINT `ck_ton_deposit_dispatch` CHECK ((`platform_signature` IS NULL AND `dispatch_hash` IS NULL AND `state` IN ('accepted','review')) OR (`platform_signature` IS NOT NULL AND `dispatch_hash` IS NOT NULL AND `state` IN ('signed','review','credited','failed'))),
 ADD CONSTRAINT `ck_ton_deposit_credit` CHECK ((`state`='credited' AND `receive_hash` IS NOT NULL AND `actual_fee_nano` IS NOT NULL AND `actual_fee_nano`>0 AND `credit_voucher_id` IS NOT NULL AND `credited_usd` IS NOT NULL AND `credited_usd`>0) OR (`state`<>'credited' AND `credit_voucher_id` IS NULL AND `credited_usd` IS NULL));

ALTER TABLE `ton_deposit_order` ADD CONSTRAINT `ck_ton_deposit_jetton_costs` CHECK ((jetton_sender_fee_nano IS NULL AND jetton_excess_nano IS NULL AND jetton_reserve_nano IS NULL AND (relay_surplus_nano IS NULL OR (jetton_payment_key IS NULL AND receive_hash IS NOT NULL AND actual_fee_nano IS NOT NULL AND relay_surplus_nano BETWEEN 0 AND 3000000)) AND (jetton_payment_key IS NULL OR state <> 'credited')) OR (jetton_payment_key IS NOT NULL AND receive_hash IS NOT NULL AND actual_fee_nano IS NOT NULL AND jetton_sender_fee_nano IS NOT NULL AND jetton_sender_fee_nano BETWEEN 0 AND actual_fee_nano AND jetton_excess_nano IS NOT NULL AND jetton_excess_nano>0 AND jetton_reserve_nano IS NOT NULL AND jetton_reserve_nano>=0 AND relay_surplus_nano IS NOT NULL AND relay_surplus_nano>=0));

ALTER TABLE ton_deposit_order ADD CONSTRAINT ck_ton_deposit_platform_storage CHECK (platform_storage_nano IS NULL OR (actual_fee_nano IS NOT NULL AND platform_storage_nano >= 0 AND platform_storage_nano <= actual_fee_nano - COALESCE(jetton_sender_fee_nano,0)));

ALTER TABLE sol_deposit_order
 ADD CONSTRAINT fk_sol_gas_hold FOREIGN KEY (failure_fee_hold_id) REFERENCES account_hold(id),
 ADD CONSTRAINT ck_sol_gas_authorization CHECK (
   (failure_fee_cap_usd IS NULL AND failure_fee_hold_id IS NULL AND failure_fee_outcome='') OR
   (failure_fee_cap_usd IS NOT NULL AND accepted_at IS NOT NULL AND failure_fee_cap_usd>=0 AND
    ((failure_fee_cap_usd=0 AND failure_fee_hold_id IS NULL) OR (failure_fee_cap_usd>0 AND failure_fee_hold_id IS NOT NULL)))),
 ADD CONSTRAINT ck_sol_gas_settlement CHECK (
   (failure_fee_outcome='' AND failure_fee_charged_usd IS NULL AND failure_fee_settled_at IS NULL AND failure_fee_review_reason='') OR
   (failure_fee_outcome IN ('covered_on_chain','not_executed','below_cent','ordinary_failure','platform_fault') AND
    failure_fee_charged_usd IS NOT NULL AND failure_fee_settled_at IS NOT NULL AND
    failure_fee_charged_usd BETWEEN 0 AND failure_fee_cap_usd AND (failure_fee_outcome='ordinary_failure' OR failure_fee_charged_usd=0) AND
    ((failure_fee_outcome IN ('ordinary_failure','platform_fault'))=(failure_fee_review_reason<>''))));

ALTER TABLE base_deposit_order
 ADD CONSTRAINT fk_base_deposit_gas_hold FOREIGN KEY (failure_fee_hold_id) REFERENCES account_hold(id),
 ADD CONSTRAINT ck_base_deposit_gas_authorization CHECK (
   (failure_fee_cap_usd IS NULL AND failure_fee_hold_id IS NULL AND failure_fee_outcome='') OR
   (failure_fee_cap_usd IS NOT NULL AND accepted_at IS NOT NULL AND failure_fee_cap_usd>=0 AND
    ((failure_fee_cap_usd=0 AND failure_fee_hold_id IS NULL) OR (failure_fee_cap_usd>0 AND failure_fee_hold_id IS NOT NULL)))),
 ADD CONSTRAINT ck_base_deposit_gas_settlement CHECK (
   (failure_fee_outcome='' AND failure_fee_charged_usd IS NULL AND failure_fee_settled_at IS NULL AND failure_fee_review_reason='') OR
   (failure_fee_outcome IN ('covered_on_chain','not_executed','below_cent','ordinary_failure','platform_fault') AND
    failure_fee_charged_usd IS NOT NULL AND failure_fee_settled_at IS NOT NULL AND
    failure_fee_charged_usd BETWEEN 0 AND failure_fee_cap_usd AND (failure_fee_outcome='ordinary_failure' OR failure_fee_charged_usd=0) AND
    ((failure_fee_outcome IN ('ordinary_failure','platform_fault'))=(failure_fee_review_reason<>''))));

ALTER TABLE ton_deposit_order
 ADD CONSTRAINT fk_ton_deposit_gas_hold FOREIGN KEY (failure_fee_hold_id) REFERENCES account_hold(id),
 ADD CONSTRAINT ck_ton_deposit_gas_authorization CHECK (
   (failure_fee_cap_usd IS NULL AND failure_fee_hold_id IS NULL AND failure_fee_outcome='') OR
   (failure_fee_cap_usd IS NOT NULL AND accepted_at IS NOT NULL AND failure_fee_cap_usd>=0 AND
    ((failure_fee_cap_usd=0 AND failure_fee_hold_id IS NULL) OR (failure_fee_cap_usd>0 AND failure_fee_hold_id IS NOT NULL)))),
 ADD CONSTRAINT ck_ton_deposit_gas_settlement CHECK (
   (failure_fee_outcome='' AND failure_fee_charged_usd IS NULL AND failure_fee_settled_at IS NULL AND failure_fee_review_reason='') OR
   (failure_fee_outcome IN ('covered_on_chain','not_executed','below_cent','ordinary_failure','platform_fault') AND
    failure_fee_cap_usd IS NOT NULL AND failure_fee_charged_usd IS NOT NULL AND failure_fee_settled_at IS NOT NULL AND
    failure_fee_charged_usd BETWEEN 0 AND failure_fee_cap_usd AND (failure_fee_outcome='ordinary_failure' OR failure_fee_charged_usd=0) AND
    ((failure_fee_outcome IN ('ordinary_failure','platform_fault'))=(failure_fee_review_reason<>'')))),
 ADD CONSTRAINT ck_ton_deposit_failure_audit CHECK (
   (failure_audit_seqno IS NULL AND failure_audit_shard IS NULL AND state <> 'failed') OR
   (failure_audit_seqno IS NOT NULL AND failure_audit_seqno > 0 AND failure_audit_shard IS NOT NULL AND state = 'failed'
    AND execution_failed = 1 AND receive_hash IS NULL AND actual_fee_nano IS NOT NULL AND platform_storage_nano IS NOT NULL AND failure_fee_cap_usd IS NOT NULL));

ALTER TABLE ton_deposit_order ADD CONSTRAINT ck_ton_relay_shortfall CHECK (failure_platform_shortfall IS NULL OR
    (failure_platform_shortfall IN (0,1) AND execution_failed=1 AND actual_fee_nano IS NOT NULL AND platform_storage_nano IS NOT NULL AND receive_hash IS NULL
     AND (failure_platform_shortfall=0 OR failure_fee_outcome IN ('','platform_fault'))));
