CREATE TABLE `merchant_webhook` (
  `merchant_id` bigint NOT NULL,
  `version` bigint NOT NULL,
  `endpoint` varchar(512) NOT NULL,
  `updated_at` datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (`merchant_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `merchant_delivery` (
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
  UNIQUE KEY `uk_delivery_order` (`order_id`),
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

ALTER TABLE merchant_webhook
  ADD CONSTRAINT fk_webhook_merchant FOREIGN KEY (merchant_id) REFERENCES merchant_profile(id),
  ADD CONSTRAINT ck_webhook_version CHECK (version > 0);
ALTER TABLE merchant_delivery
  ADD CONSTRAINT fk_delivery_merchant FOREIGN KEY (merchant_id) REFERENCES merchant_webhook(merchant_id),
  ADD CONSTRAINT fk_delivery_order FOREIGN KEY (order_id) REFERENCES merchant_order(id),
  ADD CONSTRAINT ck_delivery_order CHECK ((order_id IS NULL AND order_no='' AND amount_usd=0) OR (order_id IS NOT NULL AND order_no<>'' AND amount_usd>0)),
  ADD CONSTRAINT ck_delivery_state CHECK ((state IN ('pending','sending') AND due_at IS NOT NULL) OR (state IN ('delivered','attention') AND due_at IS NULL)),
  ADD CONSTRAINT ck_delivery_attempts CHECK (attempts>=round_attempts AND round_attempts>=0 AND endpoint_version>0);
ALTER TABLE merchant_delivery_attempt
  ADD CONSTRAINT fk_attempt_delivery FOREIGN KEY (delivery_id) REFERENCES merchant_delivery(id),
  ADD CONSTRAINT ck_attempt_outcome CHECK ((outcome='sending' AND finished_at IS NULL) OR (outcome IN ('accepted','http_error','bad_ack','timeout','unreachable','unknown','endpoint_changed') AND finished_at IS NOT NULL));
