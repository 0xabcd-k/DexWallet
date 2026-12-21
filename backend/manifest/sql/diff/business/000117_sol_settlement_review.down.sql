ALTER TABLE merchant_sol_settlement
  ADD CONSTRAINT ck_settlement_review_rollback CHECK (accepted_quote_id IS NULL);
ALTER TABLE merchant_sol_settlement
  DROP FOREIGN KEY fk_sol_settlement_quote,
  DROP CHECK ck_sol_settlement_review,
  DROP CHECK ck_sol_settlement_decision,
  DROP CHECK ck_sol_settlement_request,
  DROP CHECK ck_settlement_review_rollback,
  ADD CONSTRAINT ck_sol_settlement_state CHECK (
    (state='quoted' AND submitted_at IS NULL AND reviewed_at IS NULL AND review_reason='') OR
    (submitted_at IS NOT NULL AND submitted_at<expires_at AND (
      (state='pending' AND reviewed_at IS NULL AND review_reason='') OR
      (state='rejected' AND reviewed_at IS NOT NULL AND review_reason<>''))));
ALTER TABLE merchant_sol_settlement
  DROP INDEX idx_sol_settlement_quote,
  DROP COLUMN accepted_quote_id,
  DROP COLUMN requested_at,
  DROP COLUMN request_fee_lamports;
DROP TABLE merchant_sol_settlement_quote;
