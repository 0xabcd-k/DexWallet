ALTER TABLE merchant_ton_fee_quote ADD CONSTRAINT ck_ton_payment_rollback CHECK (accepted_at IS NULL);
DROP TABLE merchant_ton_change;
ALTER TABLE merchant_ton_fee_quote DROP CHECK ck_ton_payment_rollback, DROP CHECK ck_ton_fee_lifecycle, DROP INDEX ix_ton_payment_day, DROP COLUMN accepted_at, DROP COLUMN change_due_nano,
ADD CONSTRAINT ck_ton_fee_lifecycle CHECK (
    (reserved_at IS NULL AND released_at IS NULL AND active_slot IS NULL AND failure_hold_id IS NULL AND change_hold_id IS NULL)
    OR (reserved_at IS NOT NULL AND reserved_at < expires_at AND (
      (released_at IS NULL AND active_slot IS NOT NULL AND active_slot=1)
      OR (released_at IS NOT NULL AND released_at>=reserved_at AND active_slot IS NULL))));
ALTER TABLE merchant_order DROP INDEX uk_order_ton_quote, DROP COLUMN ton_quote_idx;
