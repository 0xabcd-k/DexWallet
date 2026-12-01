CREATE TEMPORARY TABLE merchant_sol_rollback_guard (n bigint NOT NULL CHECK (n=0));
INSERT INTO merchant_sol_rollback_guard SELECT COUNT(*) FROM deposit_quote_confirmation WHERE JSON_EXTRACT(snapshot_json,'$.MerchantOrderIdx') IS NOT NULL;
DROP TEMPORARY TABLE merchant_sol_rollback_guard;
ALTER TABLE merchant_order DROP CHECK ck_merchant_order_state,
  ADD CONSTRAINT ck_merchant_order_state CHECK (state IN ('open','closed','paid')),
  DROP INDEX idx_order_sol_payer_day, DROP INDEX uk_order_sol_quote,
  DROP COLUMN sol_payer_id, DROP COLUMN sol_accepted_at, DROP COLUMN sol_quote_idx, DROP COLUMN paid_fee_usd;
