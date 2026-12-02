ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT ck_hold_source CHECK (business_id > 0 AND business_type IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee'));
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
ALTER TABLE merchant_base_gas_grant
 ADD CONSTRAINT fk_base_grant_order FOREIGN KEY (quote_idx) REFERENCES merchant_base_payment(quote_idx),
 ADD CONSTRAINT fk_base_grant_hold FOREIGN KEY (hold_id) REFERENCES account_hold(id),
 ADD CONSTRAINT ck_base_grant CHECK (purpose IN ('payment','change') AND cap_usd>=0 AND REGEXP_LIKE(used_wei,'^(0|[1-9][0-9]{0,77})$') AND
 ((outcome='' AND charged_usd IS NULL) OR (outcome IN ('covered_on_chain','not_executed','ordinary_failure','platform_fault','returned','budget_used') AND charged_usd BETWEEN 0 AND cap_usd AND charged_usd IS NOT NULL)));
ALTER TABLE base_payout
 ADD COLUMN merchant_budget_wei VARCHAR(78) NULL,
 ADD COLUMN merchant_cost_decision VARCHAR(20) NOT NULL DEFAULT '',
 ADD COLUMN merchant_cost_reason VARCHAR(512) CHARACTER SET utf8mb4 NOT NULL DEFAULT '';
ALTER TABLE base_payout ADD CONSTRAINT ck_base_change_budget CHECK (
 (merchant_budget_wei IS NULL AND merchant_cost_decision='') OR
 (merchant_budget_wei IS NOT NULL AND request_key LIKE 'merchant-change:%' AND REGEXP_LIKE(merchant_budget_wei,'^[1-9][0-9]{0,77}$') AND
 (merchant_cost_decision='' OR (merchant_cost_decision IN ('ordinary','platform_fault') AND state IN ('confirmed','failed') AND merchant_return_fee_wei IS NOT NULL))));
