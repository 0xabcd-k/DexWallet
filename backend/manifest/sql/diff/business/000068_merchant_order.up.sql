CREATE TABLE `merchant_order` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `merchant_id` bigint NOT NULL,
  `order_no` varchar(64) NOT NULL,
  `merchant_name` varchar(120) NOT NULL,
  `title` varchar(120) NOT NULL,
  `note` varchar(512) NOT NULL DEFAULT '',
  `amount_usd` decimal(20,2) NOT NULL,
  `valid_minutes` bigint NOT NULL,
  `methods` varchar(32) NOT NULL,
  `share_token` char(32) NOT NULL,
  `pay_url` varchar(2048) NOT NULL,
  `telegram_url` varchar(2048) NOT NULL DEFAULT '',
  `state` varchar(16) NOT NULL,
  `created_at` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `expires_at` datetime(3) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_merchant_order_no` (`merchant_id`,`order_no`),
  UNIQUE KEY `uk_merchant_order_share` (`share_token`),
  KEY `idx_merchant_orders` (`merchant_id`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
ALTER TABLE `merchant_order`
  ADD CONSTRAINT `fk_order_merchant` FOREIGN KEY (`merchant_id`) REFERENCES `merchant_profile` (`id`),
  ADD CONSTRAINT `ck_order_amount` CHECK (`amount_usd`>0 AND `valid_minutes` BETWEEN 1 AND 1440 AND `expires_at`>`created_at`),
  ADD CONSTRAINT `ck_merchant_order_state` CHECK (`state` IN ('open','closed'));
