ALTER TABLE merchant_sol_settlement_attempt ADD CONSTRAINT ck_sol_attempt_rollback CHECK (payout_id IS NULL);
DROP TABLE merchant_sol_settlement_attempt;
ALTER TABLE merchant_sol_settlement
  DROP FOREIGN KEY fk_sol_settlement_payout,
  DROP CHECK ck_sol_settlement_execution,
  DROP CHECK ck_sol_settlement_accounting,
  DROP CHECK ck_sol_settlement_review,
  DROP CHECK ck_sol_settlement_decision,
  DROP CHECK ck_sol_settlement_request,
  ADD CONSTRAINT ck_sol_settlement_review CHECK (
    (state='quoted' AND submitted_at IS NULL AND accepted_quote_id IS NULL) OR
    (state IN ('pending','approved','requested','rejected') AND submitted_at IS NOT NULL AND submitted_at<expires_at)),
  ADD CONSTRAINT ck_sol_settlement_decision CHECK (
    (state IN ('quoted','pending') AND reviewed_at IS NULL AND review_reason='') OR
    (state IN ('approved','requested','rejected') AND reviewed_at IS NOT NULL AND review_reason<>'')),
  ADD CONSTRAINT ck_sol_settlement_request CHECK (
    (state NOT IN ('approved','requested') OR accepted_quote_id IS NOT NULL) AND
    ((state='requested' AND requested_at IS NOT NULL AND request_fee_lamports>0) OR
     (state<>'requested' AND requested_at IS NULL AND request_fee_lamports=0)));
ALTER TABLE merchant_sol_settlement
  DROP INDEX uk_sol_settlement_payout,
  DROP COLUMN payout_id,
  DROP COLUMN payout_signature,
  DROP COLUMN used_fee_lamports,
  DROP COLUMN network_fee_lamports,
  DROP COLUMN charged_usd,
  DROP COLUMN closed_at;
ALTER TABLE merchant_sol_settlement_quote DROP COLUMN previous_payout_id;
