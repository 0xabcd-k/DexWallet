ALTER TABLE merchant_order
  ADD COLUMN `sol_quote_idx` char(32) DEFAULT NULL,
  ADD COLUMN `sol_payer_id` bigint DEFAULT NULL,
  ADD COLUMN `sol_accepted_at` datetime(3) DEFAULT NULL,
  ADD COLUMN `paid_fee_usd` varchar(80) NOT NULL DEFAULT '0.00',
  ADD UNIQUE KEY uk_order_sol_quote (sol_quote_idx),
  ADD KEY idx_order_sol_payer_day (sol_payer_id,sol_accepted_at),
  DROP CHECK ck_merchant_order_state,
  ADD CONSTRAINT ck_merchant_order_state CHECK (state IN ('open','closed','paid','processing'));
