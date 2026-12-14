CREATE TABLE `merchant_combined_base_return` (
  id BIGINT NOT NULL AUTO_INCREMENT,
  event_id BIGINT NOT NULL,
  attempt_id BIGINT NOT NULL,
  eligibility VARCHAR(24) NOT NULL,
  responsibility VARCHAR(16) NOT NULL DEFAULT '',
  reviewed_by VARCHAR(96) NOT NULL DEFAULT '',
  review_reason VARCHAR(512) NOT NULL DEFAULT '',
  reviewed_at DATETIME(3) NULL,
  fee_quote_idx CHAR(32) NULL,
  usd_per_eth DECIMAL(36,18) NULL,
  fee_cap_wei VARCHAR(78) NOT NULL DEFAULT '',
  fee_cap_usd DECIMAL(20,2) NULL,
  quote_expires_at DATETIME(3) NULL,
  authorized_at DATETIME(3) NULL,
  fee_hold_id BIGINT NULL,
  payout_id BIGINT NULL,
  payout_attempt INT NOT NULL DEFAULT 0,
  used_wei VARCHAR(78) NOT NULL DEFAULT '0',
  charged_usd DECIMAL(20,2) NULL,
  returned_at DATETIME(3) NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_base_return_event (event_id),
  UNIQUE KEY uk_base_return_quote (fee_quote_idx),
  UNIQUE KEY uk_base_return_hold (fee_hold_id),
  UNIQUE KEY uk_base_return_payout (payout_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
ALTER TABLE merchant_combined_base_return
 ADD CONSTRAINT fk_base_return_event FOREIGN KEY (event_id) REFERENCES chain_transfer_event(id),
 ADD CONSTRAINT fk_base_return_origin FOREIGN KEY (attempt_id) REFERENCES merchant_combined_base_quote(id),
 ADD CONSTRAINT fk_base_return_hold FOREIGN KEY (fee_hold_id) REFERENCES account_hold(id),
 ADD CONSTRAINT fk_base_return_payout FOREIGN KEY (payout_id) REFERENCES base_payout(id),
 ADD CONSTRAINT ck_base_return_review CHECK ((responsibility='' AND reviewed_at IS NULL) OR (eligibility='verified' AND responsibility IN ('payer','platform') AND reviewed_at IS NOT NULL AND reviewed_by<>'' AND review_reason<>'')),
 ADD CONSTRAINT ck_base_return_consent CHECK (authorized_at IS NULL OR (responsibility='payer' AND fee_quote_idx IS NOT NULL AND usd_per_eth IS NOT NULL AND usd_per_eth>0 AND fee_cap_wei<>'' AND fee_cap_usd IS NOT NULL AND fee_cap_usd>=0 AND quote_expires_at IS NOT NULL AND authorized_at<quote_expires_at)),
 ADD CONSTRAINT ck_base_return_signed CHECK (payout_id IS NULL OR responsibility='platform' OR (authorized_at IS NOT NULL AND (fee_hold_id IS NOT NULL)=(fee_cap_usd>0))),
 ADD CONSTRAINT ck_base_return_paid CHECK ((returned_at IS NULL AND charged_usd IS NULL) OR ((returned_at IS NOT NULL OR (used_wei=fee_cap_wei AND responsibility='payer')) AND payout_id IS NOT NULL AND charged_usd IS NOT NULL AND charged_usd>=0 AND charged_usd<=COALESCE(fee_cap_usd,0)));
ALTER TABLE base_receive_candidate MODIFY request_id BIGINT NULL, ADD COLUMN combined_quote_idx CHAR(32) NULL AFTER request_id;
ALTER TABLE base_receive_candidate
 ADD CONSTRAINT fk_base_candidate_quote FOREIGN KEY (combined_quote_idx) REFERENCES merchant_combined_base_quote(quote_idx),
 ADD CONSTRAINT ck_base_candidate_owner CHECK ((request_id IS NULL)<>(combined_quote_idx IS NULL) AND (combined_quote_idx IS NULL OR event_kind='evm_value'));
ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT ck_hold_source CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return', 'combined_return_ata', 'combined_base_principal', 'combined_base_return'));
