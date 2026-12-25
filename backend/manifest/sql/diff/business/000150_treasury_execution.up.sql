ALTER TABLE `treasury_move`
  DROP CHECK `ck_move_state`,
  ADD COLUMN `payout_id` bigint DEFAULT NULL,
  ADD COLUMN `payout_signature` varchar(88) NOT NULL DEFAULT '',
  ADD COLUMN `actual_fee_lamports` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `funded_lamports` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `failure_evidence` mediumtext DEFAULT NULL,
  ADD COLUMN `finished_at` timestamp(6) NULL,
  ADD UNIQUE KEY `uk_move_payout` (`payout_id`),
  ADD CONSTRAINT `ck_move_state` CHECK (
    ((`state` IN ('pending','approved','sending') AND `active_sender` IS NOT NULL AND `active_sender`=`sender`)
      OR (`state` IN ('rejected','cancelled','delivered','failed') AND `active_sender` IS NULL))
    AND ((`state`='cancelled')=(`cancel_reason`<>''))
    AND ((`state` IN ('pending','cancelled') AND `reviewer_id`=0 AND `reviewed_at` IS NULL AND `review_reason`='')
      OR (`state` IN ('approved','rejected','cancelled','sending','delivered','failed') AND `reviewer_id`>0 AND `reviewer_id`<>`applicant_id` AND `reviewed_at` IS NOT NULL AND `review_reason`<>''))),
  ADD CONSTRAINT `ck_move_execution` CHECK (
    ((`state` IN ('sending','delivered','failed') AND `payout_id` IS NOT NULL AND `payout_signature`<>'')
      OR (`state` NOT IN ('sending','delivered','failed') AND `payout_id` IS NULL AND `payout_signature`=''))
    AND ((`state` IN ('delivered','failed') AND `finished_at` IS NOT NULL AND `actual_fee_lamports`>0)
      OR (`state` NOT IN ('delivered','failed') AND `finished_at` IS NULL AND `actual_fee_lamports`=0))
    AND ((`state`='failed')=(`failure_evidence` IS NOT NULL))
    AND `funded_lamports`>=0 AND (`state`='delivered' OR `funded_lamports`=0));
