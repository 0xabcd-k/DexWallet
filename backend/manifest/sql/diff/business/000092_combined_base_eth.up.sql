ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return', 'combined_return_ata', 'combined_base_principal'));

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

ALTER TABLE merchant_order ADD COLUMN combined_base_id BIGINT DEFAULT NULL, ADD UNIQUE KEY uk_order_combined_base (combined_base_id);
ALTER TABLE merchant_combined_base_quote
  ADD CONSTRAINT fk_combined_base_order FOREIGN KEY (order_id) REFERENCES merchant_order(id),
  ADD CONSTRAINT fk_combined_base_payer FOREIGN KEY (payer_id) REFERENCES user(id),
  ADD CONSTRAINT fk_combined_base_principal FOREIGN KEY (principal_hold_id) REFERENCES account_hold(id),
  ADD CONSTRAINT ck_combined_base_funds CHECK (balance_usd>0),
  ADD CONSTRAINT ck_combined_base_lifecycle CHECK (
    (state='offered' AND reserved_at IS NULL AND principal_hold_id IS NULL)
    OR (state IN ('reserved_unsigned','accepted','settled','failed','released')
      AND reserved_at IS NOT NULL AND reserved_at<expires_at AND principal_hold_id IS NOT NULL));
ALTER TABLE merchant_order ADD CONSTRAINT fk_order_combined_base FOREIGN KEY (combined_base_id) REFERENCES merchant_combined_base_quote(id);
