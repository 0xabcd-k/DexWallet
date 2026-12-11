ALTER TABLE merchant_combined_sol_return ADD COLUMN fee_rule VARCHAR(20) NOT NULL DEFAULT 'success_only', ADD CONSTRAINT ck_sol_return_fee_rule CHECK (fee_rule='success_only' OR (fee_rule='cumulative_v1' AND responsibility='payer' AND authorized_at IS NOT NULL));

CREATE TABLE `merchant_sol_return_attempt` (
  payout_id BIGINT NOT NULL,
  return_id BIGINT NOT NULL,
  blockhash_slot BIGINT NOT NULL DEFAULT 0,
  scan_json MEDIUMTEXT NULL,
  outcome VARCHAR(16) NOT NULL DEFAULT 'pending',
  failure_json MEDIUMTEXT NULL,
  network_fee BIGINT NOT NULL DEFAULT 0,
  replacement_id BIGINT NULL,
  fee_bearer VARCHAR(12) NOT NULL DEFAULT '',
  operator_name VARCHAR(96) NOT NULL DEFAULT '',
  decision_reason VARCHAR(512) NOT NULL DEFAULT '',
  PRIMARY KEY (payout_id),
  UNIQUE KEY uk_sol_return_replacement(replacement_id),
  KEY ix_sol_return_attempts(return_id,payout_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

ALTER TABLE merchant_sol_return_attempt
 ADD CONSTRAINT fk_sol_return_attempt_payout FOREIGN KEY(payout_id) REFERENCES solana_payout(id),
 ADD CONSTRAINT fk_sol_return_attempt_case FOREIGN KEY(return_id) REFERENCES merchant_combined_sol_return(id),
 ADD CONSTRAINT fk_sol_return_replacement FOREIGN KEY(replacement_id) REFERENCES solana_payout(id),
 ADD CONSTRAINT ck_sol_return_attempt_proof CHECK (blockhash_slot>=0 AND
    ((outcome='pending' AND failure_json IS NULL AND network_fee=0) OR
     (outcome='absent' AND scan_json IS NOT NULL AND failure_json IS NULL AND network_fee=0) OR
     (outcome='failed' AND failure_json IS NOT NULL AND network_fee>0))),
 ADD CONSTRAINT ck_sol_return_attempt_review CHECK (
    (replacement_id IS NULL AND fee_bearer='' AND operator_name='' AND decision_reason='') OR
    ((replacement_id IS NULL OR replacement_id<>payout_id) AND operator_name<>'' AND decision_reason<>'' AND
      ((outcome='absent' AND fee_bearer='none') OR (outcome='failed' AND fee_bearer IN ('payer','platform')))));

INSERT INTO merchant_sol_return_attempt(payout_id,return_id) SELECT payout_id,id FROM merchant_combined_sol_return WHERE payout_id IS NOT NULL;
