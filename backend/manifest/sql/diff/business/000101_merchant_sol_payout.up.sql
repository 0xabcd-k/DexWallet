CREATE TABLE `merchant_sol_refund_attempt` (
  `payout_id` bigint NOT NULL,
  `refund_id` bigint NOT NULL,
  `blockhash_slot` bigint NOT NULL,
  `scan_json` mediumtext NULL,
  `outcome` varchar(16) NOT NULL DEFAULT 'pending',
  `failure_json` mediumtext NULL,
  `network_fee` bigint NOT NULL DEFAULT 0,
  `fee_bearer` varchar(12) NOT NULL DEFAULT '',
  `operator_name` varchar(96) NOT NULL DEFAULT '',
  `decision_reason` varchar(512) NOT NULL DEFAULT '',
  `decided_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`payout_id`),
  KEY `ix_sol_refund_attempt` (`refund_id`,`payout_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
ALTER TABLE merchant_sol_refund_attempt
  ADD CONSTRAINT fk_sol_execution_origin FOREIGN KEY (refund_id) REFERENCES merchant_sol_refund(id),
  ADD CONSTRAINT fk_sol_execution_send FOREIGN KEY (payout_id) REFERENCES solana_payout(id),
  ADD CONSTRAINT ck_sol_execution_attempt CHECK (blockhash_slot>0 AND
    ((outcome='pending' AND network_fee=0 AND failure_json IS NULL AND fee_bearer='') OR
     (outcome='delivered' AND network_fee>0 AND failure_json IS NULL AND fee_bearer='merchant') OR
     (outcome='absent' AND network_fee=0 AND scan_json IS NOT NULL AND fee_bearer='none') OR
     (outcome='failed' AND network_fee>0 AND failure_json IS NOT NULL AND fee_bearer IN ('','merchant','platform')))),
  ADD CONSTRAINT ck_sol_execution_review CHECK (
    (outcome='failed' AND fee_bearer<>'' AND decided_at IS NOT NULL AND operator_name<>'' AND decision_reason<>'') OR
    ((outcome<>'failed' OR fee_bearer='') AND decided_at IS NULL AND operator_name='' AND decision_reason=''));
ALTER TABLE merchant_sol_refund
  DROP CHECK ck_sol_refund_active, DROP CHECK ck_sol_refund_state,
  ADD COLUMN `returned_at` datetime(6) DEFAULT NULL FIRST,
  ADD COLUMN `voucher_id` bigint DEFAULT NULL FIRST,
  ADD COLUMN `charged_fee_usd` decimal(20,2) DEFAULT NULL FIRST,
  ADD COLUMN `merchant_lamports` bigint NOT NULL DEFAULT 0 FIRST,
  ADD COLUMN `payout_signature` varchar(88) NOT NULL DEFAULT '' FIRST,
  ADD COLUMN `payout_id` bigint DEFAULT NULL FIRST,
  ADD UNIQUE KEY uk_sol_refund_payout (payout_id),
  ADD UNIQUE KEY uk_sol_refund_voucher (voucher_id),
  ADD CONSTRAINT fk_sol_refund_payout FOREIGN KEY (payout_id) REFERENCES merchant_sol_refund_attempt(payout_id),
  ADD CONSTRAINT fk_sol_refund_voucher FOREIGN KEY (voucher_id) REFERENCES ledger_voucher(id),
  ADD CONSTRAINT ck_sol_execution_send CHECK (merchant_lamports>=0 AND
    ((state IN ('quoted','pending','approved','rejected') AND payout_id IS NULL AND payout_signature='' AND merchant_lamports=0) OR
     (state IN ('paying','fee_review','retry_ready','exhausted','refunded') AND payout_id IS NOT NULL AND payout_signature<>''))),
  ADD CONSTRAINT ck_sol_execution_paid CHECK (
    (state='refunded' AND voucher_id IS NOT NULL AND returned_at IS NOT NULL AND charged_fee_usd IS NOT NULL AND charged_fee_usd BETWEEN 0 AND fee_cap_usd) OR
    (state<>'refunded' AND voucher_id IS NULL AND returned_at IS NULL AND charged_fee_usd IS NULL)),
  ADD CONSTRAINT ck_sol_execution_active CHECK (
    (state IN ('pending','approved','paying','fee_review','retry_ready','exhausted','refunded') AND active_order_id IS NOT NULL AND active_order_id=order_id) OR
    (state IN ('quoted','rejected') AND active_order_id IS NULL)),
  ADD CONSTRAINT ck_sol_execution_state CHECK (
    ((state='quoted' AND submitted_at IS NULL AND reason='') OR
     (state<>'quoted' AND submitted_at IS NOT NULL AND submitted_at<expires_at AND reason<>'')) AND
    ((state IN ('quoted','pending') AND reviewed_at IS NULL AND review_reason='') OR
     (state IN ('approved','rejected','paying','fee_review','retry_ready','exhausted','refunded') AND reviewed_at IS NOT NULL AND review_reason<>'')));
ALTER TABLE merchant_delivery
  DROP CHECK ck_delivery_refund,
  ADD COLUMN sol_refund_id bigint DEFAULT NULL FIRST,
  ADD CONSTRAINT fk_delivery_sol FOREIGN KEY (sol_refund_id) REFERENCES merchant_sol_refund(id),
  ADD CONSTRAINT ck_delivery_source CHECK (
    (event_version=1 AND refund_id IS NULL AND sol_refund_id IS NULL) OR
    (event_version=2 AND order_id IS NOT NULL AND ((refund_id IS NULL)<>(sol_refund_id IS NULL))));
