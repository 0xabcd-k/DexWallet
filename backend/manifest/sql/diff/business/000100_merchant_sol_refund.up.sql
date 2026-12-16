CREATE TABLE `merchant_sol_refund` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `order_id` bigint NOT NULL,
  `previous_id` bigint NOT NULL,
  `active_order_id` bigint DEFAULT NULL,
  `state` varchar(24) NOT NULL,
  `payment_signature` varchar(88) NOT NULL,
  `sender` varchar(44) NOT NULL,
  `recipient` varchar(44) NOT NULL,
  `principal_lamports` bigint NOT NULL,
  `fee_cap_lamports` bigint NOT NULL,
  `usd_per_sol` varchar(80) NOT NULL,
  `principal_usd` decimal(20,2) NOT NULL,
  `fee_cap_usd` decimal(20,2) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `reason` varchar(512) NOT NULL DEFAULT '',
  `review_reason` varchar(512) NOT NULL DEFAULT '',
  `created_at` datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  `submitted_at` datetime(6) DEFAULT NULL,
  `reviewed_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_sol_refund_active` (`active_order_id`),
  KEY `ix_sol_refund_order` (`order_id`,`id`),
  KEY `ix_sol_refund_queue` (`state`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
ALTER TABLE merchant_sol_refund
  ADD CONSTRAINT fk_sol_refund_order FOREIGN KEY (order_id) REFERENCES merchant_order(id),
  ADD CONSTRAINT ck_sol_refund_amount CHECK (principal_lamports>0 AND fee_cap_lamports>0 AND principal_usd>0 AND fee_cap_usd>=0 AND sender<>recipient),
  ADD CONSTRAINT ck_sol_refund_active CHECK (
    (state IN ('pending','approved') AND active_order_id IS NOT NULL AND active_order_id=order_id) OR
    (state IN ('quoted','rejected') AND active_order_id IS NULL)),
  ADD CONSTRAINT ck_sol_refund_state CHECK (
    ((state='quoted' AND submitted_at IS NULL AND reason='') OR
     (state<>'quoted' AND submitted_at IS NOT NULL AND submitted_at<expires_at AND reason<>'')) AND
    ((state IN ('quoted','pending') AND reviewed_at IS NULL AND review_reason='') OR
     (state IN ('approved','rejected') AND reviewed_at IS NOT NULL AND review_reason<>'')));
