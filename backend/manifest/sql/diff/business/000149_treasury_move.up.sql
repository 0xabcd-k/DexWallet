CREATE TABLE `treasury_move` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `applicant_id` bigint NOT NULL,
  `request_key` varchar(64) NOT NULL,
  `network` varchar(32) NOT NULL,
  `purpose` varchar(16) NOT NULL,
  `sender` varchar(68) NOT NULL,
  `recipient` varchar(68) NOT NULL,
  `asset_id` varchar(128) NOT NULL,
  `amount_atoms` varchar(20) NOT NULL,
  `fee_lamports` bigint NOT NULL,
  `funding_lamports` bigint NOT NULL,
  `reason` varchar(512) NOT NULL,
  `state` varchar(16) NOT NULL,
  `active_sender` varchar(68) DEFAULT NULL,
  `reviewer_id` bigint NOT NULL DEFAULT 0,
  `review_reason` varchar(512) NOT NULL DEFAULT '',
  `reviewed_at` timestamp(6) NULL,
  `cancel_reason` varchar(512) NOT NULL DEFAULT '',
  `created_at` timestamp(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  `updated_at` timestamp(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_move_request` (`applicant_id`,`request_key`),
  UNIQUE KEY `uk_move_active` (`network`,`active_sender`),
  KEY `idx_move_state` (`state`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

ALTER TABLE `treasury_move`
  ADD CONSTRAINT `ck_move_details` CHECK (
    `network`='solana-devnet' AND `purpose` IN ('sweep','rebalance') AND `sender`<>`recipient`
    AND `applicant_id`>0 AND `fee_lamports`>0 AND `funding_lamports`>=0 AND `reason`<>''),
  ADD CONSTRAINT `ck_move_state` CHECK (
    ((`state` IN ('pending','approved') AND `active_sender` IS NOT NULL AND `active_sender`=`sender`)
      OR (`state` IN ('rejected','cancelled') AND `active_sender` IS NULL))
    AND ((`state`='cancelled')=(`cancel_reason`<>''))
    AND ((`state` IN ('pending','cancelled') AND `reviewer_id`=0 AND `reviewed_at` IS NULL AND `review_reason`='')
      OR (`state` IN ('approved','rejected','cancelled') AND `reviewer_id`>0 AND `reviewer_id`<>`applicant_id` AND `reviewed_at` IS NOT NULL AND `review_reason`<>'')));
