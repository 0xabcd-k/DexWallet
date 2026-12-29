-- Keep every TON intent and its evidence until it is safe to downgrade.
ALTER TABLE `treasury_move` ADD CONSTRAINT `ck_move_before_ton` CHECK (`network`<>'ton-testnet');
ALTER TABLE `treasury_move`
  DROP CHECK `ck_move_details`,
  DROP CHECK `ck_move_execution`,
  DROP CHECK `ck_move_ton`,
  DROP CHECK `ck_move_before_ton`,
  DROP INDEX `uk_move_ton`,
  DROP COLUMN `ton_intent_id`,
  DROP COLUMN `fee_cap_nano`,
  DROP COLUMN `estimated_fee_nano`,
  DROP COLUMN `estimated_gain_nano`,
  DROP COLUMN `estimated_funding_nano`,
  DROP COLUMN `actual_fee_nano`,
  DROP COLUMN `actual_gain_nano`,
  DROP COLUMN `funded_nano`,
  DROP COLUMN `storage_nano`,
  DROP COLUMN `jetton_evidence`,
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
  ADD CONSTRAINT `ck_move_execution` CHECK (
    ((`state` IN ('sending','delivered','failed') AND COALESCE(`payout_id`,`base_payout_id`,`tron_payout_id`) IS NOT NULL AND `payout_signature`<>'')
      OR (`state` NOT IN ('sending','delivered','failed') AND `payout_id` IS NULL AND `base_payout_id` IS NULL AND `tron_payout_id` IS NULL AND `payout_signature`=''))
    AND ((`state` IN ('delivered','failed') AND `finished_at` IS NOT NULL
          AND ((`actual_fee_sun` IS NOT NULL AND `actual_fee_sun`>=0) OR `actual_fee_lamports`>0 OR REGEXP_LIKE(`actual_fee_wei`,'^[1-9][0-9]{0,77}$')))
      OR (`state` NOT IN ('delivered','failed') AND `finished_at` IS NULL AND `actual_fee_sun` IS NULL AND `actual_fee_lamports`=0 AND `actual_fee_wei`=''))
    AND ((`state`='failed')=(`failure_evidence` IS NOT NULL))
    AND `funded_lamports`>=0 AND (`state`='delivered' OR `funded_lamports`=0));
