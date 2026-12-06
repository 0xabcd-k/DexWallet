ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT ck_hold_source CHECK (business_id > 0 AND business_type IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee','ton_merchant_failure','ton_merchant_change'));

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
  `failure_hold_id` BIGINT NULL,
  `change_hold_id` BIGINT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY uk_ton_fee_quote (quote_idx),
  UNIQUE KEY uk_ton_fee_active (payer_id,order_id,active_slot),
  KEY ix_ton_fee_expiry (active_slot,expires_at,id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

ALTER TABLE merchant_ton_fee_quote
  ADD CONSTRAINT fk_ton_fee_order FOREIGN KEY (order_id) REFERENCES merchant_order(id),
  ADD CONSTRAINT fk_ton_fee_failure_hold FOREIGN KEY (failure_hold_id) REFERENCES account_hold(id),
  ADD CONSTRAINT fk_ton_fee_change_hold FOREIGN KEY (change_hold_id) REFERENCES account_hold(id),
  ADD CONSTRAINT ck_ton_fee_lifecycle CHECK (
    (reserved_at IS NULL AND released_at IS NULL AND active_slot IS NULL AND failure_hold_id IS NULL AND change_hold_id IS NULL)
    OR (reserved_at IS NOT NULL AND reserved_at < expires_at AND (
      (released_at IS NULL AND active_slot IS NOT NULL AND active_slot=1)
      OR (released_at IS NOT NULL AND released_at>=reserved_at AND active_slot IS NULL))));
