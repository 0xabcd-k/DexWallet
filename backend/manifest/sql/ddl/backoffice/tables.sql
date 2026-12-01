CREATE TABLE `admin_user` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `email` varchar(254) COLLATE utf8mb4_bin NOT NULL,
  `password_hash` varchar(100) NOT NULL,
  `status` varchar(16) NOT NULL DEFAULT 'active',
  `auth_version` bigint NOT NULL DEFAULT 1,
  `must_change_password` tinyint NOT NULL DEFAULT 1,
  `created_at` timestamp(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  `updated_at` timestamp(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (`id`), UNIQUE KEY `uk_email` (`email`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_user` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `email` varchar(254) COLLATE utf8mb4_bin NOT NULL,
  `password_hash` varchar(100) NOT NULL,
  `status` varchar(16) NOT NULL DEFAULT 'active',
  `auth_version` bigint NOT NULL DEFAULT 1,
  `must_change_password` tinyint NOT NULL DEFAULT 1,
  `created_at` timestamp(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  `updated_at` timestamp(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (`id`), UNIQUE KEY `uk_email` (`email`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `backoffice_audit` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `actor_realm` varchar(16) NOT NULL,
  `actor_id` bigint NOT NULL DEFAULT 0,
  `action` varchar(32) NOT NULL,
  `target_realm` varchar(16) NOT NULL,
  `target_id` bigint NOT NULL DEFAULT 0,
  `target_email` varchar(254) NOT NULL DEFAULT '',
  `before_value` varchar(512) NOT NULL DEFAULT '',
  `after_value` varchar(512) NOT NULL DEFAULT '',
  `reason` varchar(512) NOT NULL DEFAULT '',
  `result` varchar(16) NOT NULL,
  `trace_id` varchar(64) NOT NULL DEFAULT '',
  `created_at` timestamp(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (`id`), KEY `idx_created` (`created_at`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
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
