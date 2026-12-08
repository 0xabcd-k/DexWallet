ALTER TABLE merchant_ton_change ADD `failure_state` VARCHAR(24) NOT NULL DEFAULT '', ADD `used_failure_nano` BIGINT NOT NULL DEFAULT 0;
CREATE TABLE `merchant_ton_change_failure` (
  `body_hash` CHAR(64) NOT NULL,
  `quote_idx` CHAR(32) NOT NULL,
  `sender_tx` CHAR(64) NOT NULL,
  `seqno` BIGINT NOT NULL,
  `valid_until` BIGINT NOT NULL,
  `sent_nano` BIGINT NOT NULL,
  `platform_signature` CHAR(128) NOT NULL,
  `fee_nano` BIGINT NOT NULL,
  `storage_nano` BIGINT NOT NULL,
  `platform_shortfall` TINYINT NOT NULL,
  `evidence_json` JSON NOT NULL,
  `decision` VARCHAR(24) NOT NULL DEFAULT '',
  `reason` VARCHAR(512) CHARACTER SET utf8mb4 NOT NULL DEFAULT '',
  `reviewed_at` DATETIME(3) NULL,
  PRIMARY KEY (body_hash),
  UNIQUE KEY uk_ton_change_failed_tx (sender_tx),
  UNIQUE KEY uk_ton_change_failed_seq (quote_idx,seqno)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;
ALTER TABLE merchant_ton_change ADD CONSTRAINT ck_ton_change_retry CHECK
  (used_failure_nano>=0 AND failure_state IN ('','awaiting_review','retry_ready','budget_exhausted') AND
   (failure_state='' OR receive_hash IS NULL) AND (failure_state<>'budget_exhausted' OR charged_usd IS NOT NULL));
ALTER TABLE merchant_ton_change_failure
  ADD CONSTRAINT fk_ton_change_failure FOREIGN KEY (quote_idx) REFERENCES merchant_ton_change(quote_idx),
  ADD CONSTRAINT ck_ton_change_failure_cost CHECK (fee_nano>=storage_nano AND storage_nano>=0 AND platform_shortfall IN (0,1)),
  ADD CONSTRAINT ck_ton_change_decision CHECK (
    (decision='' AND reviewed_at IS NULL AND reason='') OR
    (decision IN ('ordinary_failure','platform_fault') AND reviewed_at IS NOT NULL AND reason<>'' AND
     (platform_shortfall=0 OR decision='platform_fault')));
