ALTER TABLE merchant_sol_settlement_quote
  ADD COLUMN `usd_per_eth` varchar(80) NOT NULL DEFAULT '',
  ADD COLUMN `net_wei` decimal(65,0) NOT NULL DEFAULT 0,
  ADD COLUMN `fee_cap_wei` decimal(65,0) NOT NULL DEFAULT 0;

ALTER TABLE merchant_sol_settlement
  ADD COLUMN `usd_per_eth` varchar(80) NOT NULL DEFAULT '',
  ADD COLUMN `net_wei` decimal(65,0) NOT NULL DEFAULT 0,
  ADD COLUMN `fee_cap_wei` decimal(65,0) NOT NULL DEFAULT 0,
  ADD COLUMN `base_payout_id` bigint DEFAULT NULL,
  ADD COLUMN `request_fee_wei` decimal(65,0) NOT NULL DEFAULT 0,
  ADD COLUMN `used_fee_wei` decimal(65,0) NOT NULL DEFAULT 0,
  ADD COLUMN `network_fee_wei` decimal(65,0) NOT NULL DEFAULT 0;

ALTER TABLE merchant_sol_settlement ADD UNIQUE KEY `uk_base_settlement_payout` (`base_payout_id`),
  ADD CONSTRAINT fk_settlement_base_payout FOREIGN KEY (base_payout_id) REFERENCES base_payout (id);

ALTER TABLE merchant_sol_settlement_quote
  DROP CHECK ck_sol_settlement_quote,
  ADD CONSTRAINT ck_sol_settlement_quote CHECK (previous_id>=0 AND (
    (net_wei=0 AND fee_cap_wei=0 AND usd_per_eth='' AND fee_cap_lamports>0
      AND ((net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0)
       OR (net_lamports=0 AND net_token_atoms>0 AND usd_per_token<>'' AND funding_cap_lamports>=0)))
    OR (net_lamports=0 AND fee_cap_lamports=0 AND net_token_atoms=0 AND usd_per_sol='' AND usd_per_token=''
      AND funding_cap_lamports=0 AND net_wei>0 AND fee_cap_wei>0 AND usd_per_eth<>''))
    AND fee_policy<>'' AND (accepted_at IS NULL OR accepted_at<expires_at));

ALTER TABLE merchant_sol_settlement
  DROP CHECK ck_sol_settlement_terms,
  ADD CONSTRAINT ck_sol_settlement_terms CHECK (amount_usd>0 AND sender<>recipient AND (
    (network='solana-devnet' AND net_wei=0 AND fee_cap_wei=0 AND usd_per_eth='' AND fee_cap_lamports>0 AND base_payout_id IS NULL
      AND used_fee_wei=0 AND network_fee_wei=0 AND request_fee_wei=0 AND (
       (asset_id='solana-devnet:sol' AND net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0 AND funded_lamports=0)
       OR ((asset_id='solana-devnet:usdc' OR asset_id LIKE 'solana-devnet:usdt:_%') AND net_lamports=0 AND net_token_atoms>0
         AND usd_per_token<>'' AND funding_cap_lamports>=0 AND funded_lamports>=0 AND (funded_lamports=0 OR state='settled'))))
    OR (network='base-sepolia' AND asset_id='base-sepolia:eth' AND net_lamports=0 AND fee_cap_lamports=0 AND net_token_atoms=0 AND usd_per_sol='' AND usd_per_token=''
      AND funding_cap_lamports=0 AND net_wei>0 AND fee_cap_wei>0 AND usd_per_eth<>''
      AND payout_id IS NULL AND request_fee_lamports=0 AND funded_lamports=0 AND used_fee_lamports=0 AND network_fee_lamports=0
      AND used_fee_wei>=0 AND network_fee_wei>=used_fee_wei AND request_fee_wei>=0))),
  DROP CHECK ck_sol_settlement_request,
  ADD CONSTRAINT ck_sol_settlement_request CHECK (
    (state NOT IN ('approved','requested','paying','fee_review','retry_ready','settled','failed') OR accepted_quote_id IS NOT NULL) AND
    ((state IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NOT NULL AND (request_fee_lamports>0 OR request_fee_wei>0)) OR
     (state NOT IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NULL AND request_fee_lamports=0 AND request_fee_wei=0))),
  DROP CHECK ck_sol_settlement_execution,
  ADD CONSTRAINT ck_sol_settlement_execution CHECK (
    (state IN ('paying','fee_review','retry_ready','settled','failed') AND (payout_id IS NOT NULL OR base_payout_id IS NOT NULL) AND payout_signature<>'') OR
    (state NOT IN ('paying','fee_review','retry_ready','settled','failed') AND payout_id IS NULL AND base_payout_id IS NULL AND payout_signature=''));

CREATE TABLE `merchant_base_settlement_attempt` (
  `payout_id` bigint NOT NULL,
  `settlement_id` bigint NOT NULL,
  `quote_id` bigint NOT NULL,
  `budget_wei` decimal(65,0) NOT NULL,
  `actual_wei` decimal(65,0) DEFAULT NULL,
  `merchant_wei` decimal(65,0) NOT NULL DEFAULT 0,
  `failure_json` mediumtext NULL,
  `fee_bearer` varchar(12) NOT NULL DEFAULT '',
  `operator_name` varchar(96) NOT NULL DEFAULT '',
  `decision_reason` varchar(512) NOT NULL DEFAULT '',
  `decided_at` datetime(6) DEFAULT NULL,
  `voucher_id` bigint DEFAULT NULL,
  PRIMARY KEY (`payout_id`),
  KEY `ix_base_settlement_attempt` (`settlement_id`,`quote_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

ALTER TABLE merchant_base_settlement_attempt
  ADD CONSTRAINT fk_base_settlement_payment FOREIGN KEY (payout_id) REFERENCES base_payout (id),
  ADD CONSTRAINT fk_base_settlement_quote FOREIGN KEY (settlement_id,quote_id) REFERENCES merchant_sol_settlement_quote (settlement_id,id),
  ADD CONSTRAINT fk_base_settlement_voucher FOREIGN KEY (voucher_id) REFERENCES ledger_voucher (id),
  ADD CONSTRAINT ck_base_settlement_cost CHECK (budget_wei>0 AND merchant_wei>=0 AND merchant_wei<=budget_wei
    AND ((actual_wei IS NULL AND merchant_wei=0) OR (actual_wei IS NOT NULL AND actual_wei>=merchant_wei)));
