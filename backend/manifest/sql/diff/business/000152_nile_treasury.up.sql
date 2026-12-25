ALTER TABLE `treasury_move`
  DROP CHECK `ck_move_details`,
  DROP CHECK `ck_move_execution`,
  ADD COLUMN `tron_payout_id` bigint DEFAULT NULL AFTER `base_payout_id`,
  ADD COLUMN `fee_cap_sun` bigint NOT NULL DEFAULT 0 AFTER `tron_payout_id`,
  ADD COLUMN `estimated_fee_sun` bigint NOT NULL DEFAULT 0 AFTER `fee_cap_sun`,
  ADD COLUMN `energy_limit_sun` bigint NOT NULL DEFAULT 0 AFTER `estimated_fee_sun`,
  ADD COLUMN `activation_fee_sun` bigint NOT NULL DEFAULT 0 AFTER `energy_limit_sun`,
  ADD COLUMN `first_receipt_fee_sun` bigint NOT NULL DEFAULT 0 AFTER `activation_fee_sun`,
  ADD COLUMN `actual_fee_sun` bigint DEFAULT NULL AFTER `first_receipt_fee_sun`,
  ADD UNIQUE KEY `uk_move_tron` (`tron_payout_id`),
  ADD CONSTRAINT `ck_move_details` CHECK (
    `purpose` IN ('sweep','rebalance') AND `sender`<>`recipient` AND `applicant_id`>0 AND `reason`<>''
    AND ((`network`='solana-devnet' AND `fee_lamports`>0 AND `funding_lamports`>=0 AND `base_payout_id` IS NULL
          AND `fee_wei`='' AND `actual_fee_wei`='' AND CHAR_LENGTH(`amount_atoms`)<=20)
      OR (`network`='base-sepolia' AND `asset_id` IN ('base-sepolia:eth','base-sepolia:usdc') AND `payout_id` IS NULL
          AND `fee_lamports`=0 AND `funding_lamports`=0 AND `actual_fee_lamports`=0 AND `funded_lamports`=0
          AND REGEXP_LIKE(`fee_wei`,'^[1-9][0-9]{0,77}$'))
      OR (`network`='tron-nile' AND `payout_id` IS NULL AND `base_payout_id` IS NULL
          AND `fee_lamports`=0 AND `funding_lamports`=0 AND `actual_fee_lamports`=0 AND `funded_lamports`=0
          AND `fee_wei`='' AND `actual_fee_wei`=''))),
  ADD CONSTRAINT `ck_move_nile` CHECK (
    (`network`<>'tron-nile' AND `tron_payout_id` IS NULL AND `fee_cap_sun`=0 AND `estimated_fee_sun`=0
      AND `energy_limit_sun`=0 AND `activation_fee_sun`=0 AND `first_receipt_fee_sun`=0 AND `actual_fee_sun` IS NULL)
    OR (`network`='tron-nile' AND `fee_cap_sun`>0 AND `estimated_fee_sun` BETWEEN 0 AND `fee_cap_sun`
      AND `first_receipt_fee_sun` BETWEEN 0 AND `estimated_fee_sun`
      AND ((`asset_id`='tron-nile:trx' AND `energy_limit_sun`=0 AND `activation_fee_sun` BETWEEN 0 AND `estimated_fee_sun`)
        OR (`asset_id`='tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn' AND `activation_fee_sun`=0 AND `energy_limit_sun`>0 AND `energy_limit_sun`<`fee_cap_sun`)))),

  ADD CONSTRAINT `ck_move_execution` CHECK (
    ((`state` IN ('sending','delivered','failed') AND COALESCE(`payout_id`,`base_payout_id`,`tron_payout_id`) IS NOT NULL AND `payout_signature`<>'')
      OR (`state` NOT IN ('sending','delivered','failed') AND `payout_id` IS NULL AND `base_payout_id` IS NULL AND `tron_payout_id` IS NULL AND `payout_signature`=''))
    AND ((`state` IN ('delivered','failed') AND `finished_at` IS NOT NULL
          AND ((`actual_fee_sun` IS NOT NULL AND `actual_fee_sun`>=0) OR `actual_fee_lamports`>0 OR REGEXP_LIKE(`actual_fee_wei`,'^[1-9][0-9]{0,77}$')))
      OR (`state` NOT IN ('delivered','failed') AND `finished_at` IS NULL AND `actual_fee_sun` IS NULL AND `actual_fee_lamports`=0 AND `actual_fee_wei`=''))
    AND ((`state`='failed')=(`failure_evidence` IS NOT NULL))
    AND `funded_lamports`>=0 AND (`state`='delivered' OR `funded_lamports`=0));
