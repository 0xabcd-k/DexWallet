ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return'));

CREATE TABLE `merchant_combined_sol_return` (
  id BIGINT NOT NULL AUTO_INCREMENT,
  event_id BIGINT NOT NULL,
  attempt_id BIGINT NOT NULL,
  eligibility VARCHAR(24) NOT NULL,
  responsibility VARCHAR(16) NOT NULL DEFAULT '',
  reviewed_by VARCHAR(96) NOT NULL DEFAULT '',
  review_reason VARCHAR(512) NOT NULL DEFAULT '',
  reviewed_at DATETIME(3) NULL,
  fee_quote_idx CHAR(32) NULL,
  usd_per_sol DECIMAL(36,18) NULL,
  fee_cap_lamports BIGINT NULL,
  fee_cap_usd DECIMAL(20,2) NULL,
  quote_expires_at DATETIME(3) NULL,
  authorized_at DATETIME(3) NULL,
  fee_hold_id BIGINT NULL,
  payout_id BIGINT NULL,
  paid_fee_lamports BIGINT NULL,
  charged_usd DECIMAL(20,2) NULL,
  returned_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_combined_return_event (event_id),
  UNIQUE KEY uk_combined_return_quote (fee_quote_idx),
  UNIQUE KEY uk_combined_return_hold (fee_hold_id),
  UNIQUE KEY uk_combined_return_payout (payout_id),
  KEY ix_combined_return_attempt (attempt_id,id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

ALTER TABLE merchant_combined_sol_return
 ADD CONSTRAINT fk_combined_return_event FOREIGN KEY(event_id) REFERENCES chain_transfer_event(id),
 ADD CONSTRAINT fk_combined_return_attempt FOREIGN KEY(attempt_id) REFERENCES merchant_combined_sol_quote(id),
 ADD CONSTRAINT fk_combined_return_hold FOREIGN KEY(fee_hold_id) REFERENCES account_hold(id),
 ADD CONSTRAINT fk_combined_return_payout FOREIGN KEY(payout_id) REFERENCES solana_payout(id),
 ADD CONSTRAINT ck_combined_return_review CHECK (
   eligibility IN ('verified','source_review','timing_review','transfer_review','ownership_review') AND
   ((responsibility='' AND reviewed_at IS NULL AND reviewed_by='' AND review_reason='') OR
    (eligibility='verified' AND responsibility IN ('payer','platform') AND reviewed_at IS NOT NULL AND reviewed_by<>'' AND review_reason<>''))),
 ADD CONSTRAINT ck_combined_return_quote CHECK (
   (fee_quote_idx IS NULL AND usd_per_sol IS NULL AND fee_cap_lamports IS NULL AND fee_cap_usd IS NULL AND quote_expires_at IS NULL AND authorized_at IS NULL) OR
   (responsibility='payer' AND fee_quote_idx IS NOT NULL AND usd_per_sol IS NOT NULL AND usd_per_sol>0 AND fee_cap_lamports IS NOT NULL AND fee_cap_lamports>0 AND fee_cap_usd IS NOT NULL AND fee_cap_usd>=0 AND quote_expires_at IS NOT NULL AND (authorized_at IS NULL OR authorized_at<quote_expires_at))),
 ADD CONSTRAINT ck_combined_return_payout CHECK (
   (payout_id IS NULL AND fee_hold_id IS NULL) OR
   (payout_id IS NOT NULL AND ((responsibility='platform' AND fee_hold_id IS NULL) OR
    (responsibility='payer' AND authorized_at IS NOT NULL AND ((fee_cap_usd=0 AND fee_hold_id IS NULL) OR (fee_cap_usd>0 AND fee_hold_id IS NOT NULL)))))),
 ADD CONSTRAINT ck_combined_return_settled CHECK (
   (returned_at IS NULL AND paid_fee_lamports IS NULL AND charged_usd IS NULL) OR
   (returned_at IS NOT NULL AND payout_id IS NOT NULL AND paid_fee_lamports IS NOT NULL AND paid_fee_lamports>0 AND charged_usd IS NOT NULL AND charged_usd>=0 AND
    ((responsibility='platform' AND charged_usd=0) OR (responsibility='payer' AND charged_usd<=fee_cap_usd))));

CREATE TABLE `merchant_combined_sol_collector` (
  `owner` VARCHAR(44) NOT NULL,
  `first_reserved_at` DATETIME(3) NOT NULL,
  PRIMARY KEY (`owner`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;
INSERT INTO merchant_combined_sol_collector(owner,first_reserved_at)
 SELECT JSON_UNQUOTE(JSON_EXTRACT(snapshot_json,'$.Recipient')),MIN(reserved_at) FROM merchant_combined_sol_quote
 WHERE reserved_at IS NOT NULL AND CHAR_LENGTH(JSON_UNQUOTE(JSON_EXTRACT(snapshot_json,'$.Recipient'))) BETWEEN 1 AND 44
 GROUP BY JSON_UNQUOTE(JSON_EXTRACT(snapshot_json,'$.Recipient'));

ALTER TABLE solana_receive_candidate MODIFY request_id BIGINT NULL, ADD COLUMN combined_collector VARCHAR(44) NULL,
 ADD UNIQUE KEY uk_sol_receive_combined_tx(combined_collector,signature),
 ADD CONSTRAINT ck_sol_receive_target CHECK ((request_id IS NULL)=(combined_collector IS NOT NULL));
