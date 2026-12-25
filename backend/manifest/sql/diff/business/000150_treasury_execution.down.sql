-- An active or finalized signature must retain its binding and evidence.
ALTER TABLE `treasury_move` ADD CONSTRAINT `ck_move_unsigned` CHECK (`payout_id` IS NULL);
ALTER TABLE `treasury_move`
  DROP CHECK `ck_move_unsigned`,
  DROP CHECK `ck_move_execution`,
  DROP CHECK `ck_move_state`,
  DROP INDEX `uk_move_payout`,
  DROP COLUMN `payout_id`,
  DROP COLUMN `payout_signature`,
  DROP COLUMN `actual_fee_lamports`,
  DROP COLUMN `funded_lamports`,
  DROP COLUMN `failure_evidence`,
  DROP COLUMN `finished_at`,
  ADD CONSTRAINT `ck_move_state` CHECK (
    ((`state` IN ('pending','approved') AND `active_sender` IS NOT NULL AND `active_sender`=`sender`)
      OR (`state` IN ('rejected','cancelled') AND `active_sender` IS NULL))
    AND ((`state`='cancelled')=(`cancel_reason`<>''))
    AND ((`state` IN ('pending','cancelled') AND `reviewer_id`=0 AND `reviewed_at` IS NULL AND `review_reason`='')
      OR (`state` IN ('approved','rejected','cancelled') AND `reviewer_id`>0 AND `reviewer_id`<>`applicant_id` AND `reviewed_at` IS NOT NULL AND `review_reason`<>'')));
