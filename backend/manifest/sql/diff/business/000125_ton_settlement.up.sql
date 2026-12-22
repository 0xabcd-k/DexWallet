CREATE TABLE `merchant_ton_settlement_attempt` (
  `intent_id` bigint NOT NULL,
  `settlement_id` bigint NOT NULL,
  `quote_id` bigint NOT NULL,
  `budget_nano` bigint NOT NULL,
  `actual_nano` bigint DEFAULT NULL,
  `merchant_nano` bigint NOT NULL DEFAULT 0,
  `storage_nano` bigint NOT NULL DEFAULT 0,
  `platform_shortfall` tinyint NOT NULL DEFAULT 0,
  `failure_json` mediumtext NULL,
  `fee_bearer` varchar(12) NOT NULL DEFAULT '',
  `operator_name` varchar(96) NOT NULL DEFAULT '',
  `decision_reason` varchar(512) NOT NULL DEFAULT '',
  `decided_at` datetime(6) DEFAULT NULL,
  `voucher_id` bigint DEFAULT NULL,
  PRIMARY KEY (`intent_id`),
  KEY `ix_ton_settlement_attempt` (`settlement_id`,`quote_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

ALTER TABLE merchant_sol_settlement_quote
  ADD COLUMN `usd_per_ton` varchar(80) NOT NULL DEFAULT '',
  ADD COLUMN `sent_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `estimated_gain_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `fee_cap_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `estimated_fee_nano` bigint NOT NULL DEFAULT 0,
  DROP CHECK ck_sol_settlement_quote,
  ADD CONSTRAINT ck_sol_settlement_quote CHECK (previous_id>=0 AND ((usd_per_ton='' AND sent_nano=0 AND estimated_gain_nano=0 AND fee_cap_nano=0 AND estimated_fee_nano=0 AND (
    (energy_limit_sun=0 AND estimated_energy_sun=0 AND usd_per_trx='' AND net_sun=0 AND fee_cap_sun=0 AND estimated_fee_sun=0
      AND activation_fee_sun=0 AND first_receipt_fee_sun=0 AND (
      (net_wei=0 AND first_receipt_fee_wei=0 AND fee_cap_wei=0 AND usd_per_eth='' AND fee_cap_lamports>0
        AND ((net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0)
         OR (net_lamports=0 AND net_token_atoms>0 AND usd_per_token<>'' AND funding_cap_lamports>=0)))
      OR (net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol='' AND funding_cap_lamports=0
        AND fee_cap_wei>0 AND usd_per_eth<>'' AND (
          (net_wei>0 AND net_token_atoms=0 AND usd_per_token='' AND first_receipt_fee_wei=0 AND fee_policy='base_eth_actual_shared_v1')
          OR (net_wei=0 AND net_token_atoms>0 AND usd_per_token<>'' AND first_receipt_fee_wei BETWEEN 0 AND fee_cap_wei AND fee_policy='base_usdc_actual_shared_v1')))))
    OR (net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol=''
      AND funding_cap_lamports=0 AND net_wei=0 AND fee_cap_wei=0 AND first_receipt_fee_wei=0 AND usd_per_eth=''
      AND fee_cap_sun>0 AND usd_per_trx<>'' AND estimated_fee_sun BETWEEN 0 AND fee_cap_sun
      AND ((fee_policy='nile_trx_actual_shared_v1' AND net_sun>0 AND net_token_atoms=0 AND usd_per_token=''
        AND energy_limit_sun=0 AND estimated_energy_sun=0 AND activation_fee_sun BETWEEN 0 AND estimated_fee_sun
        AND first_receipt_fee_sun BETWEEN 0 AND estimated_fee_sun)
       OR (fee_policy='nile_usdt_actual_shared_v1' AND net_sun=0 AND net_token_atoms>0 AND usd_per_token<>'' AND activation_fee_sun=0
        AND energy_limit_sun>0 AND energy_limit_sun<fee_cap_sun AND estimated_energy_sun BETWEEN 0 AND energy_limit_sun
        AND first_receipt_fee_sun BETWEEN 0 AND estimated_energy_sun
        AND estimated_fee_sun-estimated_energy_sun BETWEEN 0 AND fee_cap_sun-energy_limit_sun)))))
    OR (usd_per_ton<>'' AND sent_nano>0 AND estimated_gain_nano BETWEEN 1 AND sent_nano
     AND fee_cap_nano>0 AND estimated_fee_nano BETWEEN 0 AND fee_cap_nano
     AND net_lamports=0 AND fee_cap_lamports=0 AND net_token_atoms=0 AND usd_per_sol='' AND usd_per_token=''
     AND funding_cap_lamports=0 AND net_wei=0 AND fee_cap_wei=0 AND first_receipt_fee_wei=0 AND usd_per_eth=''
     AND energy_limit_sun=0 AND estimated_energy_sun=0 AND usd_per_trx='' AND net_sun=0 AND fee_cap_sun=0
     AND estimated_fee_sun=0 AND activation_fee_sun=0 AND first_receipt_fee_sun=0 AND fee_policy='ton_actual_shared_v1'))
    AND fee_policy<>'' AND (accepted_at IS NULL OR accepted_at<expires_at));

ALTER TABLE merchant_sol_settlement
  ADD COLUMN `usd_per_ton` varchar(80) NOT NULL DEFAULT '',
  ADD COLUMN `sent_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `estimated_gain_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `fee_cap_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `estimated_fee_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `ton_public_key` varchar(64) NOT NULL DEFAULT '',
  ADD COLUMN `used_fee_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `network_fee_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `request_fee_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `actual_gain_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `platform_storage_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `ton_intent_id` bigint DEFAULT NULL,
  DROP CHECK ck_sol_settlement_terms,
  ADD CONSTRAINT ck_sol_settlement_terms CHECK (amount_usd>0 AND sender<>recipient AND ((usd_per_ton='' AND sent_nano=0 AND estimated_gain_nano=0 AND fee_cap_nano=0 AND estimated_fee_nano=0
     AND ton_public_key='' AND used_fee_nano=0 AND network_fee_nano=0 AND request_fee_nano=0
     AND actual_gain_nano=0 AND platform_storage_nano=0 AND ton_intent_id IS NULL AND (
    (energy_limit_sun=0 AND estimated_energy_sun=0 AND usd_per_trx='' AND net_sun=0 AND fee_cap_sun=0 AND estimated_fee_sun=0
      AND activation_fee_sun=0 AND first_receipt_fee_sun=0 AND request_fee_sun=0 AND used_fee_sun=0 AND network_fee_sun=0 AND tron_payout_id IS NULL AND (
      (network='solana-devnet' AND net_wei=0 AND first_receipt_fee_wei=0 AND fee_cap_wei=0 AND usd_per_eth='' AND fee_cap_lamports>0 AND base_payout_id IS NULL
        AND used_fee_wei=0 AND network_fee_wei=0 AND request_fee_wei=0 AND (
         (asset_id='solana-devnet:sol' AND net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0 AND funded_lamports=0)
         OR ((asset_id='solana-devnet:usdc' OR asset_id LIKE 'solana-devnet:usdt:_%') AND net_lamports=0 AND net_token_atoms>0
           AND usd_per_token<>'' AND funding_cap_lamports>=0 AND funded_lamports>=0 AND (funded_lamports=0 OR state='settled'))))
      OR (network='base-sepolia' AND net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol=''
        AND funding_cap_lamports=0 AND fee_cap_wei>0 AND usd_per_eth<>'' AND (
          (asset_id='base-sepolia:eth' AND net_wei>0 AND net_token_atoms=0 AND usd_per_token='' AND first_receipt_fee_wei=0)
          OR (asset_id='base-sepolia:usdc' AND net_wei=0 AND net_token_atoms>0 AND usd_per_token<>'' AND first_receipt_fee_wei BETWEEN 0 AND fee_cap_wei))
        AND payout_id IS NULL AND request_fee_lamports=0 AND funded_lamports=0 AND used_fee_lamports=0 AND network_fee_lamports=0
        AND used_fee_wei>=0 AND network_fee_wei>=used_fee_wei AND request_fee_wei>=0)))
    OR (network='tron-nile' AND payout_id IS NULL AND base_payout_id IS NULL
      AND request_fee_wei=0 AND used_fee_wei=0 AND network_fee_wei=0 AND request_fee_lamports=0
      AND used_fee_lamports=0 AND network_fee_lamports=0 AND funded_lamports=0
      AND used_fee_sun>=0 AND network_fee_sun>=used_fee_sun AND request_fee_sun>=0
      AND net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol=''
      AND funding_cap_lamports=0 AND net_wei=0 AND fee_cap_wei=0 AND first_receipt_fee_wei=0 AND usd_per_eth=''
      AND fee_cap_sun>0 AND usd_per_trx<>'' AND estimated_fee_sun BETWEEN 0 AND fee_cap_sun
      AND ((asset_id='tron-nile:trx' AND net_sun>0 AND net_token_atoms=0 AND usd_per_token=''
        AND energy_limit_sun=0 AND estimated_energy_sun=0 AND activation_fee_sun BETWEEN 0 AND estimated_fee_sun
        AND first_receipt_fee_sun BETWEEN 0 AND estimated_fee_sun)
       OR (asset_id='tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn' AND net_sun=0 AND net_token_atoms>0 AND usd_per_token<>'' AND activation_fee_sun=0
        AND energy_limit_sun>0 AND energy_limit_sun<fee_cap_sun AND estimated_energy_sun BETWEEN 0 AND energy_limit_sun
        AND first_receipt_fee_sun BETWEEN 0 AND estimated_energy_sun
        AND estimated_fee_sun-estimated_energy_sun BETWEEN 0 AND fee_cap_sun-energy_limit_sun)))))
    OR (usd_per_ton<>'' AND sent_nano>0 AND estimated_gain_nano BETWEEN 1 AND sent_nano
     AND fee_cap_nano>0 AND estimated_fee_nano BETWEEN 0 AND fee_cap_nano
     AND net_lamports=0 AND fee_cap_lamports=0 AND net_token_atoms=0 AND usd_per_sol='' AND usd_per_token=''
     AND funding_cap_lamports=0 AND net_wei=0 AND fee_cap_wei=0 AND first_receipt_fee_wei=0 AND usd_per_eth=''
     AND energy_limit_sun=0 AND estimated_energy_sun=0 AND usd_per_trx='' AND net_sun=0 AND fee_cap_sun=0
     AND estimated_fee_sun=0 AND activation_fee_sun=0 AND first_receipt_fee_sun=0
     AND network='ton-testnet' AND asset_id='ton-testnet:ton' AND payout_id IS NULL AND base_payout_id IS NULL AND tron_payout_id IS NULL
     AND request_fee_wei=0 AND used_fee_wei=0 AND network_fee_wei=0 AND request_fee_lamports=0
     AND used_fee_lamports=0 AND network_fee_lamports=0 AND funded_lamports=0 AND request_fee_sun=0 AND used_fee_sun=0 AND network_fee_sun=0
     AND used_fee_nano>=0 AND network_fee_nano>=used_fee_nano AND request_fee_nano>=0 AND platform_storage_nano>=0
     AND ((state='settled' AND actual_gain_nano>0) OR (state<>'settled' AND actual_gain_nano=0))))),
  DROP CHECK ck_sol_settlement_request,
  ADD CONSTRAINT ck_sol_settlement_request CHECK (
    (state NOT IN ('approved','requested','paying','fee_review','retry_ready','settled','failed') OR accepted_quote_id IS NOT NULL) AND
    ((state IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NOT NULL AND (request_fee_lamports>0 OR request_fee_wei>0 OR request_fee_sun>0 OR request_fee_nano>0)) OR
     (state NOT IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NULL AND request_fee_lamports=0 AND request_fee_wei=0 AND request_fee_sun=0 AND request_fee_nano=0))),
  DROP CHECK ck_sol_settlement_execution,
  ADD CONSTRAINT ck_sol_settlement_execution CHECK (
    (state IN ('paying','fee_review','retry_ready','settled','failed') AND (payout_id IS NOT NULL OR base_payout_id IS NOT NULL OR tron_payout_id IS NOT NULL OR ton_intent_id IS NOT NULL) AND payout_signature<>'') OR
    (state NOT IN ('paying','fee_review','retry_ready','settled','failed') AND payout_id IS NULL AND base_payout_id IS NULL AND tron_payout_id IS NULL AND ton_intent_id IS NULL AND payout_signature='')),
  ADD UNIQUE KEY `uk_ton_settlement_intent` (`ton_intent_id`),
  ADD CONSTRAINT fk_settlement_ton_intent FOREIGN KEY (ton_intent_id) REFERENCES chain_send_intent (id);

ALTER TABLE merchant_ton_settlement_attempt
  ADD CONSTRAINT fk_ton_settlement_payment FOREIGN KEY (intent_id) REFERENCES chain_send_intent (id),
  ADD CONSTRAINT fk_ton_settlement_quote FOREIGN KEY (settlement_id,quote_id) REFERENCES merchant_sol_settlement_quote (settlement_id,id),
  ADD CONSTRAINT fk_ton_settlement_voucher FOREIGN KEY (voucher_id) REFERENCES ledger_voucher (id),
  ADD CONSTRAINT ck_ton_settlement_cost CHECK (budget_nano>0 AND storage_nano>=0 AND (platform_shortfall=0 OR merchant_nano=0) AND merchant_nano>=0 AND merchant_nano<=budget_nano
    AND ((actual_nano IS NULL AND merchant_nano=0) OR (actual_nano IS NOT NULL AND actual_nano>=merchant_nano)));
