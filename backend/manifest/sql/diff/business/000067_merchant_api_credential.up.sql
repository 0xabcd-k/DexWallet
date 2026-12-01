CREATE TABLE `merchant_api_credential` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `merchant_id` bigint NOT NULL,
  `version` bigint NOT NULL,
  `public_key` varchar(128) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_merchant_credential_version` (`merchant_id`,`version`),
  UNIQUE KEY `uk_merchant_credential_key` (`merchant_id`,`public_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
ALTER TABLE `merchant_api_credential`
  ADD CONSTRAINT `fk_api_credential_merchant` FOREIGN KEY (`merchant_id`) REFERENCES `merchant_profile` (`id`),
  ADD CONSTRAINT `ck_api_credential_version` CHECK (`version`>0);
