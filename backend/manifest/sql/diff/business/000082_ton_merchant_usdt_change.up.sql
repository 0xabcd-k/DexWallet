ALTER TABLE merchant_ton_fee_quote ADD COLUMN change_due_usdt DECIMAL(38,6) NULL AFTER change_due_nano,
  ADD CONSTRAINT ck_ton_usdt_change CHECK (change_due_usdt IS NULL OR (change_due_usdt >= 0 AND change_due_nano IS NULL AND accepted_at IS NOT NULL));
