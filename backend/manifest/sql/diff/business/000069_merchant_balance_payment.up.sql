CREATE TABLE `merchant_balance_payment` (
  `id` bigint NOT NULL COMMENT 'Settled merchant order ID',
  `payer_id` bigint NOT NULL,
  `voucher_id` bigint NOT NULL,
  `limit_plan_id` bigint NOT NULL,
  `amount_usd` decimal(20,2) NOT NULL,
  `created_at` datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_merchant_payment_voucher` (`voucher_id`),
  KEY `idx_payment_payer_day` (`payer_id`,`created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_payable` (
  `merchant_id` bigint NOT NULL,
  `balance_usd` decimal(20,2) NOT NULL,
  PRIMARY KEY (`merchant_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
ALTER TABLE `merchant_balance_payment`
  ADD CONSTRAINT `fk_merchant_payment_order` FOREIGN KEY (`id`) REFERENCES `merchant_order` (`id`),
  ADD CONSTRAINT `fk_merchant_payment_payer` FOREIGN KEY (`payer_id`) REFERENCES `user` (`id`),
  ADD CONSTRAINT `fk_merchant_payment_voucher` FOREIGN KEY (`voucher_id`) REFERENCES `ledger_voucher` (`id`),
  ADD CONSTRAINT `fk_merchant_payment_limit` FOREIGN KEY (`limit_plan_id`) REFERENCES `transfer_limit_plan` (`id`),
  ADD CONSTRAINT `ck_merchant_payment_amount` CHECK (`amount_usd`>0);
ALTER TABLE `merchant_payable`
  ADD CONSTRAINT `fk_merchant_payable_profile` FOREIGN KEY (`merchant_id`) REFERENCES `merchant_profile` (`id`),
  ADD CONSTRAINT `ck_merchant_payable_balance` CHECK (`balance_usd`>=0);
ALTER TABLE `merchant_order` DROP CHECK `ck_merchant_order_state`, ADD CONSTRAINT `ck_merchant_order_state` CHECK (`state` IN ('open','closed','paid'));
