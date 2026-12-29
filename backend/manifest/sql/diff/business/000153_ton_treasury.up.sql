ALTER TABLE `treasury_move`
  DROP CHECK `ck_move_details`,
  DROP CHECK `ck_move_execution`,
  ADD COLUMN `ton_intent_id` bigint DEFAULT NULL AFTER `actual_fee_sun`,
  ADD COLUMN `fee_cap_nano` bigint NOT NULL DEFAULT 0 AFTER `ton_intent_id`,
  ADD COLUMN `estimated_fee_nano` bigint NOT NULL DEFAULT 0 AFTER `fee_cap_nano`,
  ADD COLUMN `estimated_gain_nano` bigint NOT NULL DEFAULT 0 AFTER `estimated_fee_nano`,
  ADD COLUMN `estimated_funding_nano` bigint NOT NULL DEFAULT 0 AFTER `estimated_gain_nano`,
  ADD COLUMN `actual_fee_nano` bigint DEFAULT NULL AFTER `estimated_funding_nano`,
  ADD COLUMN `actual_gain_nano` bigint NOT NULL DEFAULT 0 AFTER `actual_fee_nano`,
  ADD COLUMN `funded_nano` bigint NOT NULL DEFAULT 0 AFTER `actual_gain_nano`,
  ADD COLUMN `storage_nano` bigint NOT NULL DEFAULT 0 AFTER `funded_nano`,
  ADD COLUMN `jetton_evidence` mediumtext DEFAULT NULL AFTER `storage_nano`,
  ADD UNIQUE KEY `uk_move_ton` (`ton_intent_id`),
  ADD CONSTRAINT `ck_move_details` CHECK (
    `purpose` IN ('sweep','rebalance') AND `sender`<>`recipient` AND `applicant_id`>0 AND `reason`<>''
    AND ((`network`='solana-devnet' AND `fee_lamports`>0 AND `funding_lamports`>=0 AND `base_payout_id` IS NULL
          AND `fee_wei`='' AND `actual_fee_wei`='' AND CHAR_LENGTH(`amount_atoms`)<=20)
      OR (`network`='base-sepolia' AND `asset_id` IN ('base-sepolia:eth','base-sepolia:usdc') AND `payout_id` IS NULL
          AND `fee_lamports`=0 AND `funding_lamports`=0 AND `actual_fee_lamports`=0 AND `funded_lamports`=0
          AND REGEXP_LIKE(`fee_wei`,'^[1-9][0-9]{0,77}$'))
      OR (`network` IN ('tron-nile','ton-testnet') AND `payout_id` IS NULL AND `base_payout_id` IS NULL
          AND `fee_lamports`=0 AND `funding_lamports`=0 AND `actual_fee_lamports`=0 AND `funded_lamports`=0
          AND `fee_wei`='' AND `actual_fee_wei`=''))),
  ADD CONSTRAINT `ck_move_ton` CHECK (
    (`network`<>'ton-testnet' AND `ton_intent_id` IS NULL AND `fee_cap_nano`=0 AND `estimated_fee_nano`=0
      AND `estimated_gain_nano`=0 AND `estimated_funding_nano`=0 AND `actual_fee_nano` IS NULL
      AND `actual_gain_nano`=0 AND `funded_nano`=0 AND `storage_nano`=0 AND `jetton_evidence` IS NULL)
    OR (`network`='ton-testnet' AND `fee_cap_nano`>0 AND `estimated_fee_nano` BETWEEN 0 AND `fee_cap_nano`
      AND `estimated_funding_nano` BETWEEN 0 AND `fee_cap_nano`-`estimated_fee_nano`
      AND `funded_nano`>=0 AND `storage_nano`>=0
      AND (`actual_fee_nano` IS NOT NULL OR (`storage_nano`=0 AND `funded_nano`=0))
      AND (`state`='delivered' OR `funded_nano`=0)
      AND ((`asset_id`='ton-testnet:ton' AND `estimated_funding_nano`=0 AND `funded_nano`=0 AND `jetton_evidence` IS NULL
            AND `estimated_gain_nano` BETWEEN 1 AND CAST(`amount_atoms` AS DECIMAL(38,0))
            AND ((`state`='delivered' AND `actual_gain_nano` BETWEEN 1 AND CAST(`amount_atoms` AS DECIMAL(38,0)))
              OR (`state`<>'delivered' AND `actual_gain_nano`=0)))
        OR (`asset_id`='ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e'
            AND `estimated_gain_nano`=0 AND `actual_gain_nano`=0 AND ((`state`='delivered')=(`jetton_evidence` IS NOT NULL)))))),
  ADD CONSTRAINT `ck_move_execution` CHECK (
    ((`state` IN ('sending','delivered','failed') AND COALESCE(`payout_id`,`base_payout_id`,`tron_payout_id`,`ton_intent_id`) IS NOT NULL AND `payout_signature`<>'')
      OR (`state` NOT IN ('sending','delivered','failed') AND `payout_id` IS NULL AND `base_payout_id` IS NULL AND `tron_payout_id` IS NULL AND `ton_intent_id` IS NULL AND `payout_signature`=''))
    AND ((`state` IN ('delivered','failed') AND `finished_at` IS NOT NULL
          AND ((`actual_fee_nano` IS NOT NULL AND `actual_fee_nano`>=0) OR (`actual_fee_sun` IS NOT NULL AND `actual_fee_sun`>=0) OR `actual_fee_lamports`>0 OR REGEXP_LIKE(`actual_fee_wei`,'^[1-9][0-9]{0,77}$')))
      OR (`state` NOT IN ('delivered','failed') AND `finished_at` IS NULL AND `actual_fee_nano` IS NULL AND `actual_fee_sun` IS NULL AND `actual_fee_lamports`=0 AND `actual_fee_wei`=''))
    AND ((`state`='failed')=(`failure_evidence` IS NOT NULL))
    AND `funded_lamports`>=0 AND (`state`='delivered' OR `funded_lamports`=0));
