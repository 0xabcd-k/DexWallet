ALTER TABLE merchant_combined_sol_quote DROP CHECK ck_combined_sol_lifecycle,
  ADD CONSTRAINT ck_combined_sol_lifecycle CHECK (
    (state='offered' AND reserved_at IS NULL AND released_at IS NULL AND principal_hold_id IS NULL AND failure_hold_id IS NULL)
    OR (reserved_at IS NOT NULL AND reserved_at<expires_at AND principal_hold_id IS NOT NULL
      AND ((failure_cap_usd=0 AND failure_hold_id IS NULL) OR (failure_cap_usd>0 AND failure_hold_id IS NOT NULL))
      AND ((state IN ('reserved_unsigned','accepted','settled','failed') AND released_at IS NULL) OR (state='released' AND released_at IS NOT NULL AND released_at>=reserved_at))));
