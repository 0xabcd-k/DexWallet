ALTER TABLE merchant_sol_evidence_review
  DROP CHECK ck_payment_evidence_review,
  DROP INDEX uk_payment_review_revision,
  ADD UNIQUE KEY uk_sol_review_revision (attempt_kind,source_id,revision),
  ADD CONSTRAINT ck_sol_evidence_review CHECK (
    attempt_kind IN ('payment','refund') AND source_id>0 AND signature<>'' AND revision>0
    AND operator_name<>'' AND owner_name<>'' AND missing_evidence<>'' AND next_check_at>created_at);
