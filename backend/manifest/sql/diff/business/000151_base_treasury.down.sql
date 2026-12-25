-- Never discard a Base review or its immutable transaction binding.
ALTER TABLE `treasury_move` ADD CONSTRAINT `ck_move_sol_only` CHECK (`network`='solana-devnet');
ALTER TABLE `treasury_move`
  DROP CHECK `ck_move_details`,
  DROP CHECK `ck_move_execution`,
  DROP CHECK `ck_move_sol_only`,
  DROP INDEX `uk_move_base`,
  DROP COLUMN `base_payout_id`,
  DROP COLUMN `fee_wei`,
  DROP COLUMN `actual_fee_wei`,
  MODIFY COLUMN `amount_atoms` varchar(20) NOT NULL,
  ADD CONSTRAINT `ck_move_details` CHECK (
    `network`='solana-devnet' AND `purpose` IN ('sweep','rebalance') AND `sender`<>`recipient`
    AND `applicant_id`>0 AND `fee_lamports`>0 AND `funding_lamports`>=0 AND `reason`<>''),
  ADD CONSTRAINT `ck_move_execution` CHECK (
    ((`state` IN ('sending','delivered','failed') AND `payout_id` IS NOT NULL AND `payout_signature`<>'')
      OR (`state` NOT IN ('sending','delivered','failed') AND `payout_id` IS NULL AND `payout_signature`=''))
    AND ((`state` IN ('delivered','failed') AND `finished_at` IS NOT NULL AND `actual_fee_lamports`>0)
      OR (`state` NOT IN ('delivered','failed') AND `finished_at` IS NULL AND `actual_fee_lamports`=0))
    AND ((`state`='failed')=(`failure_evidence` IS NOT NULL))
    AND `funded_lamports`>=0 AND (`state`='delivered' OR `funded_lamports`=0));
