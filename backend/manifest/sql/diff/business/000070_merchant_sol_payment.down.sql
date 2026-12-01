ALTER TABLE deposit_quote_confirmation ADD CONSTRAINT merchant_sol_rollback_guard CHECK (JSON_EXTRACT(snapshot_json,'$.MerchantOrderIdx') IS NULL);
ALTER TABLE deposit_quote_confirmation DROP CHECK merchant_sol_rollback_guard;
ALTER TABLE merchant_order DROP CHECK ck_merchant_order_state,
  ADD CONSTRAINT ck_merchant_order_state CHECK (state IN ('open','closed','paid')),
  DROP INDEX idx_order_sol_payer_day, DROP INDEX uk_order_sol_quote,
  DROP COLUMN sol_payer_id, DROP COLUMN sol_accepted_at, DROP COLUMN sol_quote_idx, DROP COLUMN paid_fee_usd;
