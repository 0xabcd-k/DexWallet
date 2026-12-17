CREATE TABLE `merchant_base_refund` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `order_id` bigint NOT NULL,
  `previous_id` bigint NOT NULL,
  `active_order_id` bigint DEFAULT NULL,
  `state` varchar(24) NOT NULL,
  `payment_hash` varchar(66) NOT NULL,
  `sender` varchar(42) NOT NULL,
  `recipient` varchar(42) NOT NULL,
  `principal_wei` decimal(65,0) NOT NULL,
  `usd_per_eth` varchar(80) NOT NULL,
  `principal_usd` decimal(20,2) NOT NULL,
  `original_cap_wei` decimal(65,0) NOT NULL,
  `fee_cap_wei` decimal(65,0) NOT NULL,
  `fee_cap_usd` decimal(20,2) NOT NULL,
  `merchant_wei` decimal(65,0) NOT NULL DEFAULT 0,
  `payout_id` bigint DEFAULT NULL,
  `payout_hash` varchar(66) NOT NULL DEFAULT '',
  `charged_fee_usd` decimal(20,2) DEFAULT NULL,
  `voucher_id` bigint DEFAULT NULL,
  `expires_at` datetime(6) NOT NULL,
  `reason` varchar(512) NOT NULL DEFAULT '',
  `review_reason` varchar(512) NOT NULL DEFAULT '',
  `submitted_at` datetime(6) DEFAULT NULL,
  `reviewed_at` datetime(6) DEFAULT NULL,
  `returned_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_base_refund_active` (`active_order_id`),
  UNIQUE KEY `uk_base_refund_payout` (`payout_id`),
  UNIQUE KEY `uk_base_refund_voucher` (`voucher_id`),
  KEY `ix_base_refund_order` (`order_id`,`id`),
  KEY `ix_base_refund_queue` (`state`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_base_refund_attempt` (
  `payout_id` bigint NOT NULL,
  `refund_id` bigint NOT NULL,
  `budget_wei` decimal(65,0) NOT NULL,
  `actual_wei` decimal(65,0) DEFAULT NULL,
  `failure_json` mediumtext NULL,
  `fee_bearer` varchar(12) NOT NULL DEFAULT '',
  `operator_name` varchar(96) NOT NULL DEFAULT '',
  `decision_reason` varchar(512) NOT NULL DEFAULT '',
  `decided_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`payout_id`),
  KEY `ix_base_refund_attempt` (`refund_id`,`payout_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_base_refund_fee` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `refund_id` bigint NOT NULL,
  `payout_id` bigint NOT NULL,
  `previous_wei` decimal(65,0) NOT NULL,
  `cap_wei` decimal(65,0) NOT NULL,
  `cap_usd` decimal(20,2) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `authorized_by` bigint DEFAULT NULL,
  `authorized_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `ix_base_refund_fee` (`refund_id`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
ALTER TABLE merchant_base_refund
 ADD CONSTRAINT fk_base_refund_order FOREIGN KEY(order_id) REFERENCES merchant_order(id),
 ADD CONSTRAINT fk_base_refund_payout FOREIGN KEY(payout_id) REFERENCES base_payout(id),
 ADD CONSTRAINT fk_base_refund_voucher FOREIGN KEY(voucher_id) REFERENCES ledger_voucher(id),
 ADD CONSTRAINT ck_base_refund_terms CHECK (principal_wei>0 AND principal_usd>0 AND fee_cap_wei>=original_cap_wei AND original_cap_wei>0
 AND merchant_wei BETWEEN 0 AND fee_cap_wei AND fee_cap_usd>=0 AND sender<>recipient),
 ADD CONSTRAINT ck_base_refund_active CHECK ((state IN ('quoted','rejected') AND active_order_id IS NULL) OR
 (state IN ('pending','approved','paying','fee_review','retry_ready','exhausted','refunded') AND active_order_id IS NOT NULL AND active_order_id=order_id)),
 ADD CONSTRAINT ck_base_refund_status CHECK (
 ((state='quoted' AND submitted_at IS NULL) OR (state<>'quoted' AND submitted_at IS NOT NULL AND submitted_at<expires_at AND reason<>'')) AND
 ((state IN ('quoted','pending') AND reviewed_at IS NULL) OR (state NOT IN ('quoted','pending') AND reviewed_at IS NOT NULL AND review_reason<>'')) AND
 ((state IN ('quoted','pending','approved','rejected') AND payout_id IS NULL AND payout_hash='') OR
 (state IN ('paying','fee_review','retry_ready','exhausted','refunded') AND payout_id IS NOT NULL AND payout_hash<>'')) AND
 ((state='refunded' AND voucher_id IS NOT NULL AND returned_at IS NOT NULL AND charged_fee_usd IS NOT NULL AND charged_fee_usd BETWEEN 0 AND fee_cap_usd) OR
 (state<>'refunded' AND voucher_id IS NULL AND returned_at IS NULL AND charged_fee_usd IS NULL)));
ALTER TABLE merchant_base_refund_attempt
 ADD CONSTRAINT fk_base_attempt_origin FOREIGN KEY(refund_id) REFERENCES merchant_base_refund(id),
 ADD CONSTRAINT fk_base_attempt_payout FOREIGN KEY(payout_id) REFERENCES base_payout(id),
 ADD CONSTRAINT ck_base_attempt_terms CHECK (budget_wei>0 AND (actual_wei IS NULL OR actual_wei>=0) AND fee_bearer IN ('','merchant','platform')
 AND (failure_json IS NULL OR (actual_wei IS NOT NULL AND ((fee_bearer='' AND decided_at IS NULL) OR (fee_bearer<>'' AND decided_at IS NOT NULL AND operator_name<>'' AND decision_reason<>'')))));
ALTER TABLE merchant_base_refund_fee
 ADD CONSTRAINT fk_base_increase_origin FOREIGN KEY(refund_id) REFERENCES merchant_base_refund(id),
 ADD CONSTRAINT fk_base_increase_attempt FOREIGN KEY(payout_id) REFERENCES merchant_base_refund_attempt(payout_id),
 ADD CONSTRAINT ck_base_fee_terms CHECK (cap_wei>previous_wei AND previous_wei>0 AND cap_usd>=0 AND
 ((authorized_at IS NULL AND authorized_by IS NULL) OR (authorized_at IS NOT NULL AND authorized_at<expires_at AND authorized_by IS NOT NULL)));
ALTER TABLE merchant_delivery DROP CHECK ck_delivery_source,
 ADD COLUMN base_refund_id bigint DEFAULT NULL FIRST,
 ADD CONSTRAINT fk_delivery_base FOREIGN KEY(base_refund_id) REFERENCES merchant_base_refund(id),
 ADD CONSTRAINT ck_delivery_refund_source CHECK (
 (event_version=1 AND refund_id IS NULL AND sol_refund_id IS NULL AND base_refund_id IS NULL) OR
 (event_version=2 AND order_id IS NOT NULL AND (refund_id IS NOT NULL)+(sol_refund_id IS NOT NULL)+(base_refund_id IS NOT NULL)=1));
