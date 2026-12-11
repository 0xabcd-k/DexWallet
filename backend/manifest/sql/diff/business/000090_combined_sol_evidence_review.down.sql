ALTER TABLE merchant_sol_evidence_review ADD CONSTRAINT sol_review_history_guard CHECK (revision=0);
DROP TABLE merchant_sol_evidence_review;
