CREATE TABLE `merchant_enterprise` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `main_account_id` bigint NOT NULL,
  `registration_region` varchar(64) DEFAULT NULL,
  `registration_number` varchar(96) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_enterprise_main_account` (`main_account_id`),
  UNIQUE KEY `uk_enterprise_registration` (`registration_region`,`registration_number`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_profile` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `enterprise_id` bigint NOT NULL,
  `state` varchar(16) NOT NULL,
  `revision` bigint NOT NULL,
  `details_json` text NOT NULL,
  `decision_reason` varchar(512) NOT NULL DEFAULT '',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_merchant_enterprise` (`enterprise_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_application` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `merchant_id` bigint NOT NULL,
  `revision` bigint NOT NULL,
  `details_json` text NOT NULL,
  `submitted_at` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_merchant_application_version` (`merchant_id`,`revision`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
ALTER TABLE `merchant_enterprise`
  ADD CONSTRAINT `fk_enterprise_main_account` FOREIGN KEY (`main_account_id`) REFERENCES `merchant_user` (`id`);
ALTER TABLE `merchant_profile`
  ADD CONSTRAINT `fk_merchant_enterprise` FOREIGN KEY (`enterprise_id`) REFERENCES `merchant_enterprise` (`id`),
  ADD CONSTRAINT `ck_merchant_state` CHECK (`state` IN ('draft','pending','returned','active','paused') AND `revision`>0);
ALTER TABLE `merchant_application`
  ADD CONSTRAINT `fk_merchant_application` FOREIGN KEY (`merchant_id`) REFERENCES `merchant_profile` (`id`);
