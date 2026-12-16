CREATE TABLE `merchant_sol_refund_fee` (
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
ALTER TABLE merchant_sol_refund_fee
  ADD CONSTRAINT fk_sol_fee_refund FOREIGN KEY (refund_id) REFERENCES merchant_sol_refund(id),
  ADD CONSTRAINT fk_sol_fee_attempt FOREIGN KEY (payout_id) REFERENCES merchant_sol_refund_attempt(payout_id),
  ADD CONSTRAINT ck_sol_fee_increase CHECK (
    previous_lamports>0 AND merchant_lamports BETWEEN 0 AND previous_lamports AND cap_lamports>previous_lamports AND
    previous_usd>=0 AND cap_usd>=previous_usd),
  ADD CONSTRAINT ck_sol_fee_consent CHECK (
    (authorized_by IS NULL AND authorized_at IS NULL) OR
    (authorized_by IS NOT NULL AND authorized_by>0 AND authorized_at IS NOT NULL AND authorized_at<expires_at));
