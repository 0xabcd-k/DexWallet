CREATE TABLE `merchant_settlement_address` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `merchant_id` bigint NOT NULL,
  `version` bigint NOT NULL,
  `network` varchar(32) NOT NULL,
  `asset_id` varchar(160) NOT NULL,
  `address` varchar(128) NOT NULL,
  `state` varchar(16) NOT NULL DEFAULT 'pending',
  `decision_reason` varchar(512) NOT NULL DEFAULT '',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_settlement_address_version` (`merchant_id`,`version`),
  KEY `idx_settlement_address_current` (`merchant_id`,`state`,`version`),
  KEY `idx_settlement_address_queue` (`state`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
ALTER TABLE `merchant_settlement_address`
  ADD CONSTRAINT `fk_settlement_address_merchant` FOREIGN KEY (`merchant_id`) REFERENCES `merchant_profile` (`id`),
  ADD CONSTRAINT `ck_settlement_address_state` CHECK (`version`>0 AND `state` IN ('pending','approved','returned'));
