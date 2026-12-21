ALTER TABLE merchant_payable
  ADD COLUMN `settlement_held_usd` decimal(20,2) NOT NULL DEFAULT 0 FIRST,
  ADD CONSTRAINT ck_merchant_settlement_held CHECK (
    settlement_held_usd>=0 AND refund_held_usd+settlement_held_usd<=balance_usd);

CREATE TABLE `merchant_sol_settlement` (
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
  KEY `idx_settlement_history` (`merchant_id`,`submitted_at`,`id`),
  KEY `idx_settlement_pending` (`state`,`submitted_at`,`id`),
  KEY `idx_settlement_address` (`merchant_id`,`address_version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

ALTER TABLE merchant_sol_settlement
  ADD CONSTRAINT fk_sol_settlement_address FOREIGN KEY (merchant_id,address_version)
    REFERENCES merchant_settlement_address (merchant_id,version),
  ADD CONSTRAINT ck_sol_settlement_terms CHECK (
    amount_usd>0 AND net_lamports>0 AND fee_cap_lamports>0 AND sender<>recipient),
  ADD CONSTRAINT ck_sol_settlement_state CHECK (
    (state='quoted' AND submitted_at IS NULL AND reviewed_at IS NULL AND review_reason='') OR
    (submitted_at IS NOT NULL AND submitted_at<expires_at AND (
      (state='pending' AND reviewed_at IS NULL AND review_reason='') OR
      (state='rejected' AND reviewed_at IS NOT NULL AND review_reason<>''))));
