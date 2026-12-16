CREATE TABLE `merchant_balance_refund` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `order_id` bigint NOT NULL,
  `attempt` bigint NOT NULL,
  `amount_usd` decimal(20,2) NOT NULL,
  `state` varchar(24) NOT NULL,
  `reason` varchar(512) NOT NULL,
  `review_reason` varchar(512) NOT NULL DEFAULT '',
  `voucher_id` bigint DEFAULT NULL,
  `created_at` datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  `reviewed_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_balance_refund_attempt` (`order_id`,`attempt`),
  UNIQUE KEY `uk_balance_refund_voucher` (`voucher_id`),
  KEY `ix_balance_refund_queue` (`state`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
ALTER TABLE merchant_payable ADD COLUMN `refund_held_usd` decimal(20,2) NOT NULL DEFAULT 0 FIRST;
ALTER TABLE merchant_delivery ADD COLUMN `event_version` bigint NOT NULL DEFAULT 1 FIRST, ADD COLUMN `refund_id` bigint DEFAULT NULL AFTER event_version,
  ADD UNIQUE KEY `uk_delivery_order_version` (`order_id`,`event_version`);
ALTER TABLE merchant_delivery DROP INDEX uk_delivery_order;
ALTER TABLE merchant_balance_refund
  ADD CONSTRAINT fk_balance_refund_payment FOREIGN KEY (order_id) REFERENCES merchant_balance_payment(id),
  ADD CONSTRAINT fk_balance_refund_voucher FOREIGN KEY (voucher_id) REFERENCES ledger_voucher(id),
  ADD CONSTRAINT ck_balance_refund_amount CHECK (attempt>0 AND amount_usd>0 AND reason<>''),
  ADD CONSTRAINT ck_balance_refund_state CHECK (
    (state IN ('awaiting_funds','pending') AND voucher_id IS NULL AND reviewed_at IS NULL AND review_reason='') OR
    (state='rejected' AND voucher_id IS NULL AND reviewed_at IS NOT NULL AND review_reason<>'') OR
    (state='refunded' AND voucher_id IS NOT NULL AND reviewed_at IS NOT NULL AND review_reason<>''));
ALTER TABLE merchant_payable ADD CONSTRAINT ck_merchant_refund_held CHECK (refund_held_usd BETWEEN 0 AND balance_usd);
ALTER TABLE merchant_delivery
  ADD CONSTRAINT fk_delivery_refund FOREIGN KEY (refund_id) REFERENCES merchant_balance_refund(id),
  ADD CONSTRAINT ck_delivery_refund CHECK ((event_version=1 AND refund_id IS NULL) OR (event_version=2 AND refund_id IS NOT NULL AND order_id IS NOT NULL));
