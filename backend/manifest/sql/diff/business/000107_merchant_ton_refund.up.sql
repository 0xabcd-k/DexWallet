CREATE TABLE `merchant_ton_refund` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `order_id` bigint NOT NULL,
  `previous_id` bigint NOT NULL,
  `active_order_id` bigint DEFAULT NULL,
  `state` varchar(24) NOT NULL,
  `payment_hash` varchar(64) NOT NULL,
  `sender` varchar(80) NOT NULL,
  `recipient` varchar(80) NOT NULL,
  `principal_nano` bigint NOT NULL,
  `usd_per_ton` varchar(80) NOT NULL,
  `principal_usd` decimal(20,2) NOT NULL,
  `original_cap_nano` bigint NOT NULL,
  `fee_cap_nano` bigint NOT NULL,
  `fee_cap_usd` decimal(20,2) NOT NULL,
  `merchant_nano` bigint NOT NULL DEFAULT 0,
  `body_hash` varchar(64) NOT NULL DEFAULT '',
  `receive_hash` char(64) DEFAULT NULL,
  `charged_fee_usd` decimal(20,2) DEFAULT NULL,
  `voucher_id` bigint DEFAULT NULL,
  `expires_at` datetime(6) NOT NULL,
  `reason` varchar(512) NOT NULL DEFAULT '',
  `review_reason` varchar(512) NOT NULL DEFAULT '',
  `submitted_at` datetime(6) DEFAULT NULL,
  `reviewed_at` datetime(6) DEFAULT NULL,
  `returned_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_ton_refund_active` (`active_order_id`),
  UNIQUE KEY `uk_ton_refund_voucher` (`voucher_id`),
  UNIQUE KEY `uk_ton_refund_receipt` (`receive_hash`),
  KEY `ix_ton_refund_order` (`order_id`,`id`),
  KEY `ix_ton_refund_queue` (`state`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;


CREATE TABLE `merchant_ton_refund_attempt` (
  `body_hash` char(64) NOT NULL,
  `refund_id` bigint NOT NULL,
  `sender` varchar(80) NOT NULL,
  `seqno` bigint NOT NULL,
  `valid_until` bigint NOT NULL,
  `sent_nano` bigint NOT NULL,
  `budget_nano` bigint NOT NULL,
  `platform_signature` char(128) NOT NULL,
  `broadcast_at` datetime(6) DEFAULT NULL,
  `sender_tx` char(64) DEFAULT NULL,
  `network_nano` bigint DEFAULT NULL,
  `storage_nano` bigint DEFAULT NULL,
  `recipient_fee_nano` bigint DEFAULT NULL,
  `gain_nano` bigint DEFAULT NULL,
  `failure_json` mediumtext NULL,
  `fee_bearer` varchar(12) NOT NULL DEFAULT '',
  `operator_name` varchar(96) CHARACTER SET utf8mb4 NOT NULL DEFAULT '',
  `decision_reason` varchar(512) CHARACTER SET utf8mb4 NOT NULL DEFAULT '',
  `decided_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`body_hash`),
  UNIQUE KEY `uk_ton_refund_sequence` (`sender`,`seqno`),
  UNIQUE KEY `uk_ton_refund_sender_tx` (`sender_tx`),
  KEY `ix_ton_refund_attempt` (`refund_id`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `merchant_ton_refund_fee` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `refund_id` bigint NOT NULL,
  `body_hash` varchar(64) NOT NULL,
  `previous_nano` bigint NOT NULL,
  `cap_nano` bigint NOT NULL,
  `cap_usd` decimal(20,2) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `authorized_by` bigint DEFAULT NULL,
  `authorized_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `ix_ton_refund_fee` (`refund_id`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
ALTER TABLE merchant_ton_refund
 ADD CONSTRAINT fk_ton_refund_order FOREIGN KEY(order_id) REFERENCES merchant_order(id),
 ADD CONSTRAINT fk_ton_refund_voucher FOREIGN KEY(voucher_id) REFERENCES ledger_voucher(id),
 ADD CONSTRAINT ck_ton_refund_terms CHECK (principal_nano>0 AND principal_usd>0 AND fee_cap_nano>=original_cap_nano AND original_cap_nano>0
 AND merchant_nano BETWEEN 0 AND fee_cap_nano AND fee_cap_usd>=0 AND sender<>recipient),
 ADD CONSTRAINT ck_ton_refund_active CHECK ((state IN ('quoted','rejected') AND active_order_id IS NULL) OR
 (state IN ('pending','approved','paying','fee_review','retry_ready','exhausted','refunded') AND active_order_id IS NOT NULL AND active_order_id=order_id)),
 ADD CONSTRAINT ck_ton_refund_status CHECK (
 ((state='quoted' AND submitted_at IS NULL) OR (state<>'quoted' AND submitted_at IS NOT NULL AND submitted_at<expires_at AND reason<>'')) AND
 ((state IN ('quoted','pending') AND reviewed_at IS NULL) OR (state NOT IN ('quoted','pending') AND reviewed_at IS NOT NULL AND review_reason<>'')) AND
 ((state IN ('quoted','pending','approved','rejected') AND body_hash='') OR
 (state IN ('paying','fee_review','retry_ready','exhausted','refunded') AND body_hash<>'')) AND
 ((state='refunded' AND receive_hash IS NOT NULL AND voucher_id IS NOT NULL AND returned_at IS NOT NULL AND charged_fee_usd IS NOT NULL AND charged_fee_usd BETWEEN 0 AND fee_cap_usd) OR
 (state<>'refunded' AND receive_hash IS NULL AND voucher_id IS NULL AND returned_at IS NULL AND charged_fee_usd IS NULL)));
ALTER TABLE merchant_ton_refund_attempt
 ADD CONSTRAINT fk_ton_attempt_refund FOREIGN KEY(refund_id) REFERENCES merchant_ton_refund(id),
 ADD CONSTRAINT ck_ton_refund_attempt CHECK (seqno>0 AND valid_until>0 AND sent_nano>0 AND budget_nano>0
 AND fee_bearer IN ('','merchant','platform') AND (network_nano IS NULL OR network_nano>=0) AND
 (failure_json IS NULL OR (sender_tx IS NOT NULL AND network_nano IS NOT NULL AND
 ((fee_bearer='' AND decided_at IS NULL) OR (fee_bearer<>'' AND decided_at IS NOT NULL AND operator_name<>'' AND decision_reason<>'')))));
ALTER TABLE merchant_ton_refund_fee
 ADD CONSTRAINT fk_ton_increase_refund FOREIGN KEY(refund_id) REFERENCES merchant_ton_refund(id),
 ADD CONSTRAINT ck_ton_increase_terms CHECK (cap_nano>previous_nano AND previous_nano>0 AND cap_usd>=0 AND
 ((authorized_at IS NULL AND authorized_by IS NULL) OR (authorized_at IS NOT NULL AND authorized_at<expires_at AND authorized_by IS NOT NULL)));
ALTER TABLE merchant_delivery DROP CHECK ck_delivery_refund_source,
 ADD COLUMN ton_refund_id bigint DEFAULT NULL FIRST,
 ADD CONSTRAINT fk_delivery_ton FOREIGN KEY(ton_refund_id) REFERENCES merchant_ton_refund(id),
 ADD CONSTRAINT ck_delivery_ton_source CHECK (
 (event_version=1 AND refund_id IS NULL AND sol_refund_id IS NULL AND base_refund_id IS NULL AND ton_refund_id IS NULL) OR
 (event_version=2 AND order_id IS NOT NULL AND (refund_id IS NOT NULL)+(sol_refund_id IS NOT NULL)+(base_refund_id IS NOT NULL)+(ton_refund_id IS NOT NULL)=1));
