CREATE TABLE `merchant_sol_evidence_review` (
  id BIGINT NOT NULL AUTO_INCREMENT,
  attempt_kind VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  source_id BIGINT NOT NULL,
  signature VARCHAR(88) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  revision BIGINT NOT NULL,
  operator_name VARCHAR(96) NOT NULL,
  owner_name VARCHAR(96) NOT NULL,
  missing_evidence VARCHAR(512) NOT NULL,
  next_check_at DATETIME(3) NOT NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_sol_review_revision (attempt_kind,source_id,revision)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

ALTER TABLE merchant_sol_evidence_review ADD CONSTRAINT ck_sol_evidence_review CHECK (
  attempt_kind IN ('payment','refund') AND source_id>0 AND signature<>'' AND revision>0
  AND operator_name<>'' AND owner_name<>'' AND missing_evidence<>'' AND next_check_at>created_at);
