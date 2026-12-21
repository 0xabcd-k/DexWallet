CREATE TABLE `merchant_sol_settlement_quote` (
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

ALTER TABLE merchant_sol_settlement_quote
  ADD CONSTRAINT fk_sol_quote_settlement FOREIGN KEY (settlement_id) REFERENCES merchant_sol_settlement (id),
  ADD CONSTRAINT ck_sol_settlement_quote CHECK (previous_id>=0 AND net_lamports>0 AND fee_cap_lamports>0
    AND fee_policy<>'' AND (accepted_at IS NULL OR accepted_at<expires_at));

ALTER TABLE merchant_sol_settlement
  DROP CHECK ck_sol_settlement_state,
  ADD COLUMN `accepted_quote_id` bigint DEFAULT NULL,
  ADD COLUMN `requested_at` datetime(3) DEFAULT NULL,
  ADD COLUMN `request_fee_lamports` bigint NOT NULL DEFAULT 0,
  ADD KEY `idx_sol_settlement_quote` (`id`,`accepted_quote_id`),
  ADD CONSTRAINT fk_sol_settlement_quote FOREIGN KEY (id,accepted_quote_id)
    REFERENCES merchant_sol_settlement_quote (settlement_id,id),
  ADD CONSTRAINT ck_sol_settlement_review CHECK (
    (state='quoted' AND submitted_at IS NULL AND accepted_quote_id IS NULL) OR
    (state IN ('pending','approved','requested','rejected') AND submitted_at IS NOT NULL AND submitted_at<expires_at)),
  ADD CONSTRAINT ck_sol_settlement_decision CHECK (
    (state IN ('quoted','pending') AND reviewed_at IS NULL AND review_reason='') OR
    (state IN ('approved','requested','rejected') AND reviewed_at IS NOT NULL AND review_reason<>'')),
  ADD CONSTRAINT ck_sol_settlement_request CHECK (
    (state NOT IN ('approved','requested') OR accepted_quote_id IS NOT NULL) AND
    ((state='requested' AND requested_at IS NOT NULL AND request_fee_lamports>0) OR
     (state<>'requested' AND requested_at IS NULL AND request_fee_lamports=0)));
