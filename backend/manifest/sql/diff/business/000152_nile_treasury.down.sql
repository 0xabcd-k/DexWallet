-- Preserve Nile requests and original txIDs, including free transfers.
ALTER TABLE `treasury_move` ADD CONSTRAINT `ck_move_before_nile` CHECK (`network`<>'tron-nile');
ALTER TABLE `treasury_move`
  DROP CHECK `ck_move_details`,
  DROP CHECK `ck_move_execution`,
  DROP CHECK `ck_move_nile`,
  DROP CHECK `ck_move_before_nile`,
  DROP INDEX `uk_move_tron`,
  DROP COLUMN `tron_payout_id`,
  DROP COLUMN `fee_cap_sun`,
  DROP COLUMN `estimated_fee_sun`,
  DROP COLUMN `energy_limit_sun`,
  DROP COLUMN `activation_fee_sun`,
  DROP COLUMN `first_receipt_fee_sun`,
  DROP COLUMN `actual_fee_sun`,
  ADD CONSTRAINT `ck_move_details` CHECK (
    `purpose` IN ('sweep','rebalance') AND `sender`<>`recipient` AND `applicant_id`>0 AND `reason`<>''
    AND ((`network`='solana-devnet' AND `fee_lamports`>0 AND `funding_lamports`>=0 AND `base_payout_id` IS NULL
          AND `fee_wei`='' AND `actual_fee_wei`='' AND CHAR_LENGTH(`amount_atoms`)<=20)
      OR (`network`='base-sepolia' AND `asset_id` IN ('base-sepolia:eth','base-sepolia:usdc') AND `payout_id` IS NULL
          AND `fee_lamports`=0 AND `funding_lamports`=0 AND `actual_fee_lamports`=0 AND `funded_lamports`=0
          AND REGEXP_LIKE(`fee_wei`,'^[1-9][0-9]{0,77}$')))),
  ADD CONSTRAINT `ck_move_execution` CHECK (
    ((`state` IN ('sending','delivered','failed') AND COALESCE(`payout_id`,`base_payout_id`) IS NOT NULL AND `payout_signature`<>'')
      OR (`state` NOT IN ('sending','delivered','failed') AND `payout_id` IS NULL AND `base_payout_id` IS NULL AND `payout_signature`=''))
    AND ((`state` IN ('delivered','failed') AND `finished_at` IS NOT NULL
          AND (`actual_fee_lamports`>0 OR REGEXP_LIKE(`actual_fee_wei`,'^[1-9][0-9]{0,77}$')))
      OR (`state` NOT IN ('delivered','failed') AND `finished_at` IS NULL AND `actual_fee_lamports`=0 AND `actual_fee_wei`=''))
    AND ((`state`='failed')=(`failure_evidence` IS NOT NULL))
    AND `funded_lamports`>=0 AND (`state`='delivered' OR `funded_lamports`=0));
