ALTER TABLE merchant_order ADD COLUMN base_quote_idx char(32) DEFAULT NULL, ADD UNIQUE KEY uk_order_base_quote (base_quote_idx);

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
ALTER TABLE base_deposit_order DROP CHECK ck_base_deposit_wire,
 ADD CONSTRAINT `ck_base_deposit_wire` CHECK ((`tx_hash` IS NULL AND `sponsor_nonce` IS NULL AND `signed_wire`='' AND `state` IN ('accepted','review'))
   OR (`tx_hash` IS NOT NULL AND `sponsor_nonce` IS NOT NULL AND `signed_wire`<>'' AND `state` IN ('signed','review','credited'))
   OR (`state`='failed' AND `asset_id`='base-sepolia:usdc' AND (
       (`finalized_height`=0 AND `actual_fee_wei`='0' AND `sponsor_nonce` IS NULL
        AND ((`tx_hash` IS NULL AND `signed_wire`='') OR (`tx_hash` IS NOT NULL AND `signed_wire`<>'')))
       OR (`finalized_height`>0 AND `actual_fee_wei`<>'' AND `sponsor_nonce` IS NOT NULL AND `tx_hash` IS NOT NULL AND `signed_wire`<>''))));

ALTER TABLE `merchant_base_payment`
  ADD CONSTRAINT `fk_merchant_base_order` FOREIGN KEY (`order_id`) REFERENCES `merchant_order` (`id`),
  ADD CONSTRAINT `fk_merchant_base_payer` FOREIGN KEY (`payer_id`) REFERENCES `user` (`id`),
  ADD CONSTRAINT `fk_merchant_base_quote` FOREIGN KEY (`quote_idx`) REFERENCES `deposit_quote_confirmation` (`quote_idx`),
  ADD CONSTRAINT `ck_merchant_base_change` CHECK (`refund_attempt`>=0 AND
      ((`settled_at` IS NULL AND `charged_atoms`='' AND `refund_atoms`='') OR
       (`settled_at` IS NOT NULL AND `charged_atoms`<>'' AND `refund_atoms`<>'')));
