CREATE TABLE `merchant_checkout_return` (
  `merchant_id` bigint NOT NULL,
  `version` bigint NOT NULL,
  `target_url` varchar(512) NOT NULL,
  PRIMARY KEY (`merchant_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
ALTER TABLE `merchant_checkout_return` ADD CONSTRAINT `fk_checkout_return_merchant`
  FOREIGN KEY (`merchant_id`) REFERENCES `merchant_profile` (`id`);
ALTER TABLE `merchant_order` ADD COLUMN `return_version` bigint NOT NULL DEFAULT 0 AFTER `pay_url`;
