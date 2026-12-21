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

CREATE TABLE `merchant_api_credential` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `merchant_id` bigint NOT NULL,
  `version` bigint NOT NULL,
  `public_key` varchar(128) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_merchant_credential_version` (`merchant_id`,`version`),
  UNIQUE KEY `uk_merchant_credential_key` (`merchant_id`,`public_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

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
  `combined_ton_id` BIGINT DEFAULT NULL,
  UNIQUE KEY uk_order_combined_ton (combined_ton_id),
  `combined_base_id` BIGINT DEFAULT NULL,
  UNIQUE KEY uk_order_combined_base (combined_base_id),
  `combined_attempt_id` BIGINT DEFAULT NULL,
  UNIQUE KEY uk_order_combined_sol (combined_attempt_id),
  `sol_quote_idx` char(32) DEFAULT NULL,
  `sol_payer_id` bigint DEFAULT NULL,
  `sol_accepted_at` datetime(3) DEFAULT NULL,
  `paid_fee_usd` varchar(80) NOT NULL DEFAULT '0.00',
  `ton_quote_idx` CHAR(32) DEFAULT NULL,
  UNIQUE KEY uk_order_ton_quote (ton_quote_idx),
  `base_quote_idx` char(32) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_merchant_order_no` (`merchant_id`,`order_no`),
  UNIQUE KEY `uk_merchant_order_share` (`share_token`),
  KEY `idx_merchant_orders` (`merchant_id`,`id`),
  UNIQUE KEY `uk_order_sol_quote` (`sol_quote_idx`),
  KEY `idx_order_sol_payer_day` (`sol_payer_id`,`sol_accepted_at`),
  UNIQUE KEY `uk_order_base_quote` (`base_quote_idx`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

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

CREATE TABLE `merchant_sol_settlement_quote` (
  `usd_per_trx` varchar(80) NOT NULL DEFAULT '',
  `net_sun` bigint NOT NULL DEFAULT 0,
  `fee_cap_sun` bigint NOT NULL DEFAULT 0,
  `estimated_fee_sun` bigint NOT NULL DEFAULT 0,
  `activation_fee_sun` bigint NOT NULL DEFAULT 0,
  `first_receipt_fee_sun` bigint NOT NULL DEFAULT 0,
  `usd_per_eth` varchar(80) NOT NULL DEFAULT '',
  `net_wei` decimal(65,0) NOT NULL DEFAULT 0,
  `fee_cap_wei` decimal(65,0) NOT NULL DEFAULT 0,
  `first_receipt_fee_wei` decimal(65,0) NOT NULL DEFAULT 0,
  `net_token_atoms` bigint NOT NULL DEFAULT 0,
  `usd_per_token` varchar(80) NOT NULL DEFAULT '',
  `funding_cap_lamports` bigint NOT NULL DEFAULT 0,
  `previous_payout_id` bigint NOT NULL DEFAULT 0,
  `id` bigint NOT NULL AUTO_INCREMENT,
  `settlement_id` bigint NOT NULL,
  `previous_id` bigint NOT NULL,
  `usd_per_sol` varchar(80) NOT NULL,
  `rate_source` varchar(128) NOT NULL,
  `rate_version` varchar(128) NOT NULL,
  `net_lamports` bigint NOT NULL,
  `fee_cap_lamports` bigint NOT NULL,
  `expires_at` datetime(3) NOT NULL,
  `fee_policy` varchar(32) NOT NULL,
  `accepted_at` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_sol_settlement_quote` (`settlement_id`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_sol_settlement` (
  `usd_per_trx` varchar(80) NOT NULL DEFAULT '',
  `net_sun` bigint NOT NULL DEFAULT 0,
  `fee_cap_sun` bigint NOT NULL DEFAULT 0,
  `estimated_fee_sun` bigint NOT NULL DEFAULT 0,
  `activation_fee_sun` bigint NOT NULL DEFAULT 0,
  `first_receipt_fee_sun` bigint NOT NULL DEFAULT 0,
  `request_fee_sun` bigint NOT NULL DEFAULT 0,
  `used_fee_sun` bigint NOT NULL DEFAULT 0,
  `network_fee_sun` bigint NOT NULL DEFAULT 0,
  `tron_payout_id` bigint DEFAULT NULL,
  `usd_per_eth` varchar(80) NOT NULL DEFAULT '',
  `net_wei` decimal(65,0) NOT NULL DEFAULT 0,
  `fee_cap_wei` decimal(65,0) NOT NULL DEFAULT 0,
  `first_receipt_fee_wei` decimal(65,0) NOT NULL DEFAULT 0,
  `base_payout_id` bigint DEFAULT NULL,
  `request_fee_wei` decimal(65,0) NOT NULL DEFAULT 0,
  `used_fee_wei` decimal(65,0) NOT NULL DEFAULT 0,
  `network_fee_wei` decimal(65,0) NOT NULL DEFAULT 0,
  `net_token_atoms` bigint NOT NULL DEFAULT 0,
  `usd_per_token` varchar(80) NOT NULL DEFAULT '',
  `funding_cap_lamports` bigint NOT NULL DEFAULT 0,
  `funded_lamports` bigint NOT NULL DEFAULT 0,
  `payout_id` bigint DEFAULT NULL,
  `payout_signature` varchar(88) NOT NULL DEFAULT '',
  `used_fee_lamports` bigint NOT NULL DEFAULT 0,
  `network_fee_lamports` bigint NOT NULL DEFAULT 0,
  `charged_usd` decimal(20,2) NOT NULL DEFAULT 0,
  `closed_at` datetime(3) DEFAULT NULL,
  `accepted_quote_id` bigint DEFAULT NULL,
  `requested_at` datetime(3) DEFAULT NULL,
  `request_fee_lamports` bigint NOT NULL DEFAULT 0,
  `id` bigint NOT NULL AUTO_INCREMENT,
  `merchant_id` bigint NOT NULL,
  `address_version` bigint NOT NULL,
  `network` varchar(32) NOT NULL,
  `asset_id` varchar(160) NOT NULL,
  `recipient` varchar(128) NOT NULL,
  `sender` varchar(128) NOT NULL,
  `amount_usd` decimal(20,2) NOT NULL,
  `usd_per_sol` varchar(80) NOT NULL,
  `rate_source` varchar(128) NOT NULL,
  `rate_version` varchar(128) NOT NULL,
  `net_lamports` bigint unsigned NOT NULL,
  `fee_cap_lamports` bigint unsigned NOT NULL,
  `expires_at` datetime(3) NOT NULL,
  `state` varchar(16) NOT NULL,
  `submitted_at` datetime(3) DEFAULT NULL,
  `reviewed_at` datetime(3) DEFAULT NULL,
  `review_reason` varchar(512) NOT NULL DEFAULT '',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_nile_settlement_payout` (`tron_payout_id`),
  UNIQUE KEY `uk_base_settlement_payout` (`base_payout_id`),
  UNIQUE KEY `uk_sol_settlement_payout` (`payout_id`),
  KEY `idx_sol_settlement_quote` (`id`,`accepted_quote_id`),
  KEY `idx_settlement_history` (`merchant_id`,`submitted_at`,`id`),
  KEY `idx_settlement_pending` (`state`,`submitted_at`,`id`),
  KEY `idx_settlement_address` (`merchant_id`,`address_version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_sol_settlement_attempt` (
  `payout_id` bigint NOT NULL,
  `settlement_id` bigint NOT NULL,
  `quote_id` bigint NOT NULL,
  `blockhash_slot` bigint NOT NULL,
  `scan_json` mediumtext NULL,
  `outcome` varchar(16) NOT NULL DEFAULT 'pending',
  `failure_json` mediumtext NULL,
  `network_fee` bigint NOT NULL DEFAULT 0,
  `merchant_fee` bigint NOT NULL DEFAULT 0,
  `fee_bearer` varchar(12) NOT NULL DEFAULT '',
  `operator_name` varchar(96) NOT NULL DEFAULT '',
  `decision_reason` varchar(512) NOT NULL DEFAULT '',
  `decided_at` datetime(6) DEFAULT NULL,
  `voucher_id` bigint DEFAULT NULL,
  PRIMARY KEY (`payout_id`),
  KEY `ix_sol_settlement_attempt` (`settlement_id`,`quote_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_nile_settlement_attempt` (
  `payout_id` bigint NOT NULL,
  `settlement_id` bigint NOT NULL,
  `quote_id` bigint NOT NULL,
  `budget_sun` bigint NOT NULL,
  `actual_sun` bigint DEFAULT NULL,
  `merchant_sun` bigint NOT NULL DEFAULT 0,
  `failure_json` mediumtext NULL,
  `fee_bearer` varchar(12) NOT NULL DEFAULT '',
  `operator_name` varchar(96) NOT NULL DEFAULT '',
  `decision_reason` varchar(512) NOT NULL DEFAULT '',
  `decided_at` datetime(6) DEFAULT NULL,
  `voucher_id` bigint DEFAULT NULL,
  PRIMARY KEY (`payout_id`),
  KEY `ix_nile_settlement_attempt` (`settlement_id`,`quote_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_base_settlement_attempt` (
  `payout_id` bigint NOT NULL,
  `settlement_id` bigint NOT NULL,
  `quote_id` bigint NOT NULL,
  `budget_wei` decimal(65,0) NOT NULL,
  `actual_wei` decimal(65,0) DEFAULT NULL,
  `merchant_wei` decimal(65,0) NOT NULL DEFAULT 0,
  `failure_json` mediumtext NULL,
  `fee_bearer` varchar(12) NOT NULL DEFAULT '',
  `operator_name` varchar(96) NOT NULL DEFAULT '',
  `decision_reason` varchar(512) NOT NULL DEFAULT '',
  `decided_at` datetime(6) DEFAULT NULL,
  `voucher_id` bigint DEFAULT NULL,
  PRIMARY KEY (`payout_id`),
  KEY `ix_base_settlement_attempt` (`settlement_id`,`quote_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_payable` (
  `settlement_held_usd` decimal(20,2) NOT NULL DEFAULT 0,
  `refund_held_usd` decimal(20,2) NOT NULL DEFAULT 0,
  `merchant_id` bigint NOT NULL,
  `balance_usd` decimal(20,2) NOT NULL,
  PRIMARY KEY (`merchant_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_base_payment` (
  `quote_idx` char(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `order_id` bigint NOT NULL,
  `payer_id` bigint NOT NULL,
  `accepted_at` datetime(3) NOT NULL,
  `settled_at` datetime(3) DEFAULT NULL,
  `broadcast_started_at` datetime(3) DEFAULT NULL,
  `charged_atoms` varchar(78) NOT NULL DEFAULT '',
  `refund_atoms` varchar(78) NOT NULL DEFAULT '',
  `refund_attempt` int NOT NULL DEFAULT 0,
  PRIMARY KEY (`quote_idx`),
  KEY `idx_base_payment_payer_day` (`payer_id`,`accepted_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_base_nonce` (
  `request_key` varchar(96) NOT NULL,
  `sender` char(42) NOT NULL,
  `nonce` bigint unsigned NOT NULL,
  PRIMARY KEY (`request_key`),
  UNIQUE KEY `uk_merchant_base_nonce` (`sender`,`nonce`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_base_gas_grant` (
  `id` BIGINT NOT NULL AUTO_INCREMENT,
  `quote_idx` CHAR(32) NOT NULL,
  `purpose` VARCHAR(12) NOT NULL,
  `cap_usd` DECIMAL(36,2) NOT NULL,
  `hold_id` BIGINT NULL,
  `used_wei` VARCHAR(78) NOT NULL DEFAULT '0',
  `outcome` VARCHAR(24) NOT NULL DEFAULT '',
  `charged_usd` DECIMAL(36,2) NULL,
  `review_reason` VARCHAR(512) CHARACTER SET utf8mb4 NOT NULL DEFAULT '',
  PRIMARY KEY (`id`),
  UNIQUE KEY uk_base_grant_purpose (quote_idx,purpose),
  UNIQUE KEY uk_base_grant_hold (hold_id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `merchant_ton_fee_quote` (
  `id` BIGINT NOT NULL AUTO_INCREMENT,
  `quote_idx` CHAR(32) NOT NULL,
  `order_id` BIGINT NOT NULL,
  `payer_id` BIGINT NOT NULL,
  `snapshot_json` TEXT NOT NULL,
  `expires_at` DATETIME(3) NOT NULL,
  `reserved_at` DATETIME(3) NULL,
  `released_at` DATETIME(3) NULL,
  `active_slot` TINYINT NULL,
  `accepted_at` DATETIME(3) NULL,
  `change_due_nano` BIGINT NULL,
  `change_due_usdt` DECIMAL(38,6) NULL,
  `combined_balance_usd` DECIMAL(20,2) NOT NULL DEFAULT 0,
  `principal_hold_id` BIGINT NULL,
  `return_event_id` BIGINT NULL,
  `return_origin_id` BIGINT NULL,
  `return_reason` VARCHAR(512) CHARACTER SET utf8mb4 NULL,
  UNIQUE KEY uk_ton_return_event (return_event_id),
  UNIQUE KEY uk_ton_principal_hold (principal_hold_id),
  KEY ix_ton_payment_day (payer_id,accepted_at),
  `failure_hold_id` BIGINT NULL,
  `change_hold_id` BIGINT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY uk_ton_fee_quote (quote_idx),
  UNIQUE KEY uk_ton_fee_active (payer_id,order_id,active_slot),
  KEY ix_ton_fee_expiry (active_slot,expires_at,id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `merchant_ton_change` (
  `quote_idx` CHAR(32) NOT NULL,
  `seqno` BIGINT NOT NULL,
  `valid_until` BIGINT NOT NULL,
  `sent_nano` BIGINT NOT NULL,
  `platform_signature` CHAR(128) NOT NULL,
  `body_hash` CHAR(64) NOT NULL,
  `broadcast_at` DATETIME(3) NULL,
  `receive_hash` CHAR(64) NULL,
  `recipient_gain_nano` BIGINT NULL,
  `sent_jetton_atoms` BIGINT NULL,
  `funding_nano` BIGINT NULL,
  `fee_nano` BIGINT NULL,
  `charged_usd` DECIMAL(36,2) NULL,
  `failure_state` VARCHAR(24) NOT NULL DEFAULT '',
  `used_failure_nano` BIGINT NOT NULL DEFAULT 0,
  PRIMARY KEY (quote_idx),
  UNIQUE KEY uk_ton_change_body (body_hash),
  UNIQUE KEY uk_ton_change_receive (receive_hash)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `merchant_ton_change_failure` (
  `body_hash` CHAR(64) NOT NULL,
  `quote_idx` CHAR(32) NOT NULL,
  `sender_tx` CHAR(64) NOT NULL,
  `seqno` BIGINT NOT NULL,
  `valid_until` BIGINT NOT NULL,
  `sent_nano` BIGINT NOT NULL,
  `platform_signature` CHAR(128) NOT NULL,
  `fee_nano` BIGINT NOT NULL,
  `storage_nano` BIGINT NOT NULL,
  `platform_shortfall` TINYINT NOT NULL,
  `evidence_json` JSON NOT NULL,
  `decision` VARCHAR(24) NOT NULL DEFAULT '',
  `reason` VARCHAR(512) CHARACTER SET utf8mb4 NOT NULL DEFAULT '',
  `reviewed_at` DATETIME(3) NULL,
  PRIMARY KEY (body_hash),
  UNIQUE KEY uk_ton_change_failed_tx (sender_tx),
  UNIQUE KEY uk_ton_change_failed_seq (quote_idx,seqno)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `merchant_combined_sol_quote` (
  `id` BIGINT NOT NULL AUTO_INCREMENT,
  `quote_idx` CHAR(32) NOT NULL,
  `order_id` BIGINT NOT NULL,
  `payer_id` BIGINT NOT NULL,
  `balance_usd` DECIMAL(20,2) NOT NULL,
  `failure_cap_usd` DECIMAL(20,2) NOT NULL,
  `expiry_scan_json` TEXT NULL,
  `snapshot_json` TEXT NOT NULL,
  `state` VARCHAR(20) NOT NULL,
  `expires_at` DATETIME(3) NOT NULL,
  `reserved_at` DATETIME(3) NULL,
  `released_at` DATETIME(3) NULL,
  `principal_hold_id` BIGINT NULL,
  `failure_hold_id` BIGINT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_combined_sol_quote (quote_idx),
  KEY ix_combined_sol_expiry (state,expires_at,id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `merchant_combined_sol_collector` (
  `owner` VARCHAR(44) NOT NULL,
  `first_reserved_at` DATETIME(3) NOT NULL,
  PRIMARY KEY (`owner`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `merchant_combined_sol_return` (
  id BIGINT NOT NULL AUTO_INCREMENT,
  event_id BIGINT NOT NULL,
  attempt_id BIGINT NOT NULL,
  eligibility VARCHAR(24) NOT NULL,
  responsibility VARCHAR(16) NOT NULL DEFAULT '',
  reviewed_by VARCHAR(96) NOT NULL DEFAULT '',
  review_reason VARCHAR(512) NOT NULL DEFAULT '',
  reviewed_at DATETIME(3) NULL,
  fee_quote_idx CHAR(32) NULL,
  usd_per_sol DECIMAL(36,18) NULL,
  fee_cap_lamports BIGINT NULL,
  fee_cap_usd DECIMAL(20,2) NULL,
  quote_expires_at DATETIME(3) NULL,
  authorized_at DATETIME(3) NULL,
  fee_rule VARCHAR(20) NOT NULL DEFAULT 'success_only',
  fee_hold_id BIGINT NULL,
  payout_id BIGINT NULL,
  paid_fee_lamports BIGINT NULL,
  charged_usd DECIMAL(20,2) NULL,
  returned_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  funding_cap_lamports BIGINT NOT NULL DEFAULT 0,
  funding_cap_usd DECIMAL(20,2) NOT NULL DEFAULT 0,
  funding_hold_id BIGINT NULL,
  charged_funding_usd DECIMAL(20,2) NOT NULL DEFAULT 0,
  PRIMARY KEY (id),
  UNIQUE KEY uk_combined_return_funding (funding_hold_id),
  UNIQUE KEY uk_combined_return_event (event_id),
  UNIQUE KEY uk_combined_return_quote (fee_quote_idx),
  UNIQUE KEY uk_combined_return_hold (fee_hold_id),
  UNIQUE KEY uk_combined_return_payout (payout_id),
  KEY ix_combined_return_attempt (attempt_id,id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_sol_return_attempt` (
  payout_id BIGINT NOT NULL,
  return_id BIGINT NOT NULL,
  blockhash_slot BIGINT NOT NULL DEFAULT 0,
  scan_json MEDIUMTEXT NULL,
  outcome VARCHAR(16) NOT NULL DEFAULT 'pending',
  failure_json MEDIUMTEXT NULL,
  network_fee BIGINT NOT NULL DEFAULT 0,
  replacement_id BIGINT NULL,
  fee_bearer VARCHAR(12) NOT NULL DEFAULT '',
  operator_name VARCHAR(96) NOT NULL DEFAULT '',
  decision_reason VARCHAR(512) NOT NULL DEFAULT '',
  PRIMARY KEY (payout_id),
  UNIQUE KEY uk_sol_return_replacement(replacement_id),
  KEY ix_sol_return_attempts(return_id,payout_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_sol_evidence_review` (
  id BIGINT NOT NULL AUTO_INCREMENT,
  attempt_kind VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  source_id BIGINT NOT NULL,
  signature VARCHAR(88) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  revision BIGINT NOT NULL,
  operator_name VARCHAR(96) NOT NULL,
  owner_name VARCHAR(96) NOT NULL,
  missing_evidence VARCHAR(512) NOT NULL,
  next_check_at DATETIME(3) NOT NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_sol_review_revision (attempt_kind,source_id,revision)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_combined_base_quote` (
  `id` BIGINT NOT NULL AUTO_INCREMENT,
  `quote_idx` CHAR(32) NOT NULL,
  `order_id` BIGINT NOT NULL,
  `payer_id` BIGINT NOT NULL,
  `balance_usd` DECIMAL(20,2) NOT NULL,
  `snapshot_json` TEXT NOT NULL,
  `state` VARCHAR(20) NOT NULL,
  `expires_at` DATETIME(3) NOT NULL,
  `reserved_at` DATETIME(3) NULL,
  `principal_hold_id` BIGINT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_combined_base_quote (quote_idx),
  UNIQUE KEY uk_combined_base_hold (principal_hold_id),
  KEY ix_combined_base_expiry (state,expires_at,id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `merchant_combined_base_return` (
  id BIGINT NOT NULL AUTO_INCREMENT,
  event_id BIGINT NOT NULL,
  attempt_id BIGINT NOT NULL,
  eligibility VARCHAR(24) NOT NULL,
  responsibility VARCHAR(16) NOT NULL DEFAULT '',
  reviewed_by VARCHAR(96) NOT NULL DEFAULT '',
  review_reason VARCHAR(512) NOT NULL DEFAULT '',
  reviewed_at DATETIME(3) NULL,
  fee_quote_idx CHAR(32) NULL,
  usd_per_eth DECIMAL(36,18) NULL,
  fee_cap_wei VARCHAR(78) NOT NULL DEFAULT '',
  fee_cap_usd DECIMAL(20,2) NULL,
  quote_expires_at DATETIME(3) NULL,
  authorized_at DATETIME(3) NULL,
  fee_hold_id BIGINT NULL,
  payout_id BIGINT NULL,
  payout_attempt INT NOT NULL DEFAULT 0,
  used_wei VARCHAR(78) NOT NULL DEFAULT '0',
  charged_usd DECIMAL(20,2) NULL,
  returned_at DATETIME(3) NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_base_return_event (event_id),
  UNIQUE KEY uk_base_return_quote (fee_quote_idx),
  UNIQUE KEY uk_base_return_hold (fee_hold_id),
  UNIQUE KEY uk_base_return_payout (payout_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_webhook` (
  `merchant_id` bigint NOT NULL,
  `version` bigint NOT NULL,
  `endpoint` varchar(512) NOT NULL,
  `updated_at` datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (`merchant_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_delivery` (
  `ton_refund_id` bigint DEFAULT NULL,
  `base_refund_id` bigint DEFAULT NULL,
  `sol_refund_id` bigint DEFAULT NULL,
  `event_version` bigint NOT NULL DEFAULT 1,
  `refund_id` bigint DEFAULT NULL,
  `id` bigint NOT NULL AUTO_INCREMENT,
  `merchant_id` bigint NOT NULL,
  `order_id` bigint DEFAULT NULL,
  `order_no` varchar(64) NOT NULL DEFAULT '',
  `amount_usd` decimal(20,2) NOT NULL DEFAULT 0,
  `endpoint_version` bigint NOT NULL,
  `state` varchar(16) NOT NULL DEFAULT 'pending',
  `attempts` bigint NOT NULL DEFAULT 0,
  `round_attempts` bigint NOT NULL DEFAULT 0,
  `due_at` datetime(6) DEFAULT NULL,
  `created_at` datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_delivery_order_version` (`order_id`,`event_version`),
  KEY `ix_delivery_due` (`due_at`,`id`),
  KEY `ix_delivery_merchant` (`merchant_id`,`id`),
  KEY `ix_delivery_number` (`merchant_id`,`order_no`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_delivery_attempt` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `delivery_id` bigint NOT NULL,
  `attempt` bigint NOT NULL,
  `endpoint_version` bigint NOT NULL,
  `outcome` varchar(32) NOT NULL,
  `http_status` int NOT NULL DEFAULT 0,
  `started_at` datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  `finished_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_delivery_attempt` (`delivery_id`,`attempt`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_sol_refund` (
  `asset_id` varchar(96) NOT NULL,
  `principal_token_atoms` bigint NOT NULL DEFAULT 0,
  `usd_per_token` varchar(80) NOT NULL DEFAULT '',
  `funding_cap_lamports` bigint NOT NULL DEFAULT 0,
  `funding_cap_usd` decimal(20,2) NOT NULL DEFAULT 0,
  `charged_funding_usd` decimal(20,2) NOT NULL DEFAULT 0,
  `payout_id` bigint DEFAULT NULL,
  `payout_signature` varchar(88) NOT NULL DEFAULT '',
  `merchant_lamports` bigint NOT NULL DEFAULT 0,
  `charged_fee_usd` decimal(20,2) DEFAULT NULL,
  `voucher_id` bigint DEFAULT NULL,
  `returned_at` datetime(6) DEFAULT NULL,
  `id` bigint NOT NULL AUTO_INCREMENT,
  `order_id` bigint NOT NULL,
  `combined_attempt_id` bigint DEFAULT NULL,
  `balance_usd` decimal(20,2) NOT NULL DEFAULT 0,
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
  UNIQUE KEY `uk_sol_refund_payout` (`payout_id`),
  UNIQUE KEY `uk_sol_refund_voucher` (`voucher_id`),
  UNIQUE KEY `uk_sol_refund_active` (`active_order_id`),
  KEY `ix_sol_refund_order` (`order_id`,`id`),
  KEY `ix_sol_refund_queue` (`state`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_sol_refund_attempt` (
  `payout_id` bigint NOT NULL,
  `refund_id` bigint NOT NULL,
  `blockhash_slot` bigint NOT NULL,
  `scan_json` mediumtext NULL,
  `outcome` varchar(16) NOT NULL DEFAULT 'pending',
  `failure_json` mediumtext NULL,
  `network_fee` bigint NOT NULL DEFAULT 0,
  `fee_bearer` varchar(12) NOT NULL DEFAULT '',
  `operator_name` varchar(96) NOT NULL DEFAULT '',
  `decision_reason` varchar(512) NOT NULL DEFAULT '',
  `decided_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`payout_id`),
  KEY `ix_sol_refund_attempt` (`refund_id`,`payout_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_sol_refund_fee` (
  `previous_funding` bigint NOT NULL DEFAULT 0,
  `funding_cap` bigint NOT NULL DEFAULT 0,
  `previous_funding_usd` decimal(20,2) NOT NULL DEFAULT 0,
  `funding_cap_usd` decimal(20,2) NOT NULL DEFAULT 0,
  `id` bigint NOT NULL AUTO_INCREMENT,
  `refund_id` bigint NOT NULL,
  `payout_id` bigint NOT NULL,
  `merchant_lamports` bigint NOT NULL,
  `previous_lamports` bigint NOT NULL,
  `cap_lamports` bigint NOT NULL,
  `usd_per_sol` varchar(80) NOT NULL,
  `previous_usd` decimal(20,2) NOT NULL,
  `cap_usd` decimal(20,2) NOT NULL,
  `created_at` datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  `expires_at` datetime(6) NOT NULL,
  `authorized_by` bigint DEFAULT NULL,
  `authorized_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `ix_sol_fee_refund` (`refund_id`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_base_refund` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `order_id` bigint NOT NULL,
  `combined_base_id` bigint DEFAULT NULL,
  `balance_usd` decimal(20,2) NOT NULL DEFAULT 0,
  `previous_id` bigint NOT NULL,
  `active_order_id` bigint DEFAULT NULL,
  `state` varchar(24) NOT NULL,
  `payment_hash` varchar(66) NOT NULL,
  `sender` varchar(42) NOT NULL,
  `recipient` varchar(42) NOT NULL,
  `asset_id` varchar(64) NOT NULL DEFAULT 'base-sepolia:eth',
  `principal_atoms` decimal(65,0) NOT NULL,
  `usd_per_usdc` varchar(80) NOT NULL DEFAULT '',
  `usd_per_eth` varchar(80) NOT NULL,
  `principal_usd` decimal(20,2) NOT NULL,
  `original_cap_wei` decimal(65,0) NOT NULL,
  `fee_cap_wei` decimal(65,0) NOT NULL,
  `fee_cap_usd` decimal(20,2) NOT NULL,
  `merchant_wei` decimal(65,0) NOT NULL DEFAULT 0,
  `payout_id` bigint DEFAULT NULL,
  `payout_hash` varchar(66) NOT NULL DEFAULT '',
  `charged_fee_usd` decimal(20,2) DEFAULT NULL,
  `voucher_id` bigint DEFAULT NULL,
  `expires_at` datetime(6) NOT NULL,
  `reason` varchar(512) NOT NULL DEFAULT '',
  `review_reason` varchar(512) NOT NULL DEFAULT '',
  `submitted_at` datetime(6) DEFAULT NULL,
  `reviewed_at` datetime(6) DEFAULT NULL,
  `returned_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_base_refund_active` (`active_order_id`),
  UNIQUE KEY `uk_base_refund_payout` (`payout_id`),
  UNIQUE KEY `uk_base_refund_voucher` (`voucher_id`),
  KEY `ix_base_refund_order` (`order_id`,`id`),
  KEY `ix_base_refund_queue` (`state`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_base_refund_attempt` (
  `payout_id` bigint NOT NULL,
  `refund_id` bigint NOT NULL,
  `budget_wei` decimal(65,0) NOT NULL,
  `actual_wei` decimal(65,0) DEFAULT NULL,
  `failure_json` mediumtext NULL,
  `fee_bearer` varchar(12) NOT NULL DEFAULT '',
  `operator_name` varchar(96) NOT NULL DEFAULT '',
  `decision_reason` varchar(512) NOT NULL DEFAULT '',
  `decided_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`payout_id`),
  KEY `ix_base_refund_attempt` (`refund_id`,`payout_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_base_refund_fee` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `refund_id` bigint NOT NULL,
  `payout_id` bigint NOT NULL,
  `previous_wei` decimal(65,0) NOT NULL,
  `cap_wei` decimal(65,0) NOT NULL,
  `cap_usd` decimal(20,2) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `authorized_by` bigint DEFAULT NULL,
  `authorized_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `ix_base_refund_fee` (`refund_id`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_ton_refund` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `order_id` bigint NOT NULL,
  `combined_ton_id` bigint DEFAULT NULL,
  `balance_usd` decimal(20,2) NOT NULL DEFAULT 0,
  `previous_id` bigint NOT NULL,
  `active_order_id` bigint DEFAULT NULL,
  `state` varchar(24) NOT NULL,
  `payment_hash` varchar(64) NOT NULL,
  `sender` varchar(80) NOT NULL,
  `recipient` varchar(80) NOT NULL,
  `principal_nano` bigint NOT NULL,
  `principal_usdt_atoms` bigint NOT NULL DEFAULT 0,
  `usd_per_usdt` varchar(80) NOT NULL DEFAULT '',
  `original_funding_nano` bigint NOT NULL DEFAULT 0,
  `funding_cap_nano` bigint NOT NULL DEFAULT 0,
  `funding_nano` bigint NOT NULL DEFAULT 0,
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
  `jetton_atoms` bigint NOT NULL DEFAULT 0,
  `funding_budget_nano` bigint NOT NULL DEFAULT 0,
  `funding_nano` bigint DEFAULT NULL,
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
  `previous_funding_nano` bigint NOT NULL DEFAULT 0,
  `funding_cap_nano` bigint NOT NULL DEFAULT 0,
  `cap_usd` decimal(20,2) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `authorized_by` bigint DEFAULT NULL,
  `authorized_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `ix_ton_refund_fee` (`refund_id`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
