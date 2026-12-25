ALTER TABLE merchant_sol_evidence_review
  DROP CHECK ck_exception_evidence_review,
  ADD CONSTRAINT ck_exception_evidence_review CHECK (
    attempt_kind IN ('payment','refund','base_payment','base_refund','ton_payment','ton_refund','receipt','sol_credit','withdrawal','out_sol','out_base','out_ton','settlement') AND source_id>0 AND signature<>'' AND revision>0
    AND operator_name<>'' AND owner_name<>'' AND missing_evidence<>'' AND next_check_at>created_at);
