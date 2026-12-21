ALTER TABLE merchant_sol_settlement_quote ADD COLUMN `previous_payout_id` bigint NOT NULL DEFAULT 0;
ALTER TABLE merchant_sol_settlement
  DROP CHECK ck_sol_settlement_review,
  DROP CHECK ck_sol_settlement_decision,
  DROP CHECK ck_sol_settlement_request,
  ADD COLUMN `payout_id` bigint DEFAULT NULL,
  ADD COLUMN `payout_signature` varchar(88) NOT NULL DEFAULT '',
  ADD COLUMN `used_fee_lamports` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `network_fee_lamports` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `charged_usd` decimal(20,2) NOT NULL DEFAULT 0,
  ADD COLUMN `closed_at` datetime(3) DEFAULT NULL,
  ADD UNIQUE KEY uk_sol_settlement_payout (payout_id),
  ADD CONSTRAINT ck_sol_settlement_review CHECK (
    (state='quoted' AND submitted_at IS NULL AND accepted_quote_id IS NULL) OR
    (state IN ('pending','approved','requested','paying','fee_review','retry_ready','settled','failed','rejected') AND submitted_at IS NOT NULL AND submitted_at<expires_at)),
  ADD CONSTRAINT ck_sol_settlement_decision CHECK (
    (state IN ('quoted','pending') AND reviewed_at IS NULL AND review_reason='') OR
    (state IN ('approved','requested','paying','fee_review','retry_ready','settled','failed','rejected') AND reviewed_at IS NOT NULL AND review_reason<>'')),
  ADD CONSTRAINT ck_sol_settlement_request CHECK (
    (state NOT IN ('approved','requested','paying','fee_review','retry_ready','settled','failed') OR accepted_quote_id IS NOT NULL) AND
    ((state IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NOT NULL AND request_fee_lamports>0) OR
     (state NOT IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NULL AND request_fee_lamports=0))),
  ADD CONSTRAINT ck_sol_settlement_execution CHECK (
    (state IN ('paying','fee_review','retry_ready','settled','failed') AND payout_id IS NOT NULL AND payout_signature<>'') OR
    (state NOT IN ('paying','fee_review','retry_ready','settled','failed') AND payout_id IS NULL AND payout_signature='')),
  ADD CONSTRAINT ck_sol_settlement_accounting CHECK (
    charged_usd>=0 AND charged_usd<=amount_usd AND used_fee_lamports>=0 AND network_fee_lamports>=used_fee_lamports AND
    ((state IN ('settled','failed'))=(closed_at IS NOT NULL))),
  ADD CONSTRAINT fk_sol_settlement_payout FOREIGN KEY (payout_id) REFERENCES solana_payout (id);

CREATE TABLE `merchant_sol_settlement_attempt` (
  `payout_id` bigint NOT NULL,
  `settlement_id` bigint NOT NULL,
  `quote_id` bigint NOT NULL,
  `blockhash_slot` bigint NOT NULL,
  `scan_json` mediumtext NULL,
  `outcome` varchar(16) NOT NULL DEFAULT 'pending',
  `failure_json` mediumtext NULL,
  `network_fee` bigint NOT NULL DEFAULT 0,
  `merchant_fee` bigint NOT NULL DEFAULT 0,
  `fee_bearer` varchar(12) NOT NULL DEFAULT '',
  `operator_name` varchar(96) NOT NULL DEFAULT '',
  `decision_reason` varchar(512) NOT NULL DEFAULT '',
  `decided_at` datetime(6) DEFAULT NULL,
  `voucher_id` bigint DEFAULT NULL,
  PRIMARY KEY (`payout_id`),
  KEY `ix_sol_settlement_attempt` (`settlement_id`,`quote_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
ALTER TABLE merchant_sol_settlement_attempt
  ADD CONSTRAINT fk_sol_attempt_payment FOREIGN KEY (payout_id) REFERENCES solana_payout (id),
  ADD CONSTRAINT fk_sol_attempt_quote FOREIGN KEY (settlement_id,quote_id) REFERENCES merchant_sol_settlement_quote (settlement_id,id),
  ADD CONSTRAINT fk_sol_attempt_voucher FOREIGN KEY (voucher_id) REFERENCES ledger_voucher (id),
  ADD CONSTRAINT ck_sol_attempt_fee CHECK (network_fee>=merchant_fee AND merchant_fee>=0 AND blockhash_slot>0);
