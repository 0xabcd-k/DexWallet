ALTER TABLE merchant_sol_refund_attempt ADD CONSTRAINT ck_sol_payout_rollback CHECK (blockhash_slot=0);
ALTER TABLE merchant_delivery DROP FOREIGN KEY fk_delivery_sol, DROP CHECK ck_delivery_source;
ALTER TABLE merchant_delivery DROP COLUMN sol_refund_id,
  ADD CONSTRAINT ck_delivery_refund CHECK ((event_version=1 AND refund_id IS NULL) OR (event_version=2 AND refund_id IS NOT NULL AND order_id IS NOT NULL));
ALTER TABLE merchant_sol_refund DROP FOREIGN KEY fk_sol_refund_payout, DROP FOREIGN KEY fk_sol_refund_voucher,
  DROP CHECK ck_sol_execution_send, DROP CHECK ck_sol_execution_paid, DROP CHECK ck_sol_execution_active, DROP CHECK ck_sol_execution_state;
ALTER TABLE merchant_sol_refund DROP INDEX uk_sol_refund_payout, DROP INDEX uk_sol_refund_voucher,
  DROP COLUMN `payout_id`, DROP COLUMN `payout_signature`, DROP COLUMN `merchant_lamports`, DROP COLUMN `charged_fee_usd`, DROP COLUMN `voucher_id`, DROP COLUMN `returned_at`,
  ADD CONSTRAINT ck_sol_refund_active CHECK (
    (state IN ('pending','approved') AND active_order_id IS NOT NULL AND active_order_id=order_id) OR
    (state IN ('quoted','rejected') AND active_order_id IS NULL)),
  ADD CONSTRAINT ck_sol_refund_state CHECK (
    ((state='quoted' AND submitted_at IS NULL AND reason='') OR
     (state<>'quoted' AND submitted_at IS NOT NULL AND submitted_at<expires_at AND reason<>'')) AND
    ((state IN ('quoted','pending') AND reviewed_at IS NULL AND review_reason='') OR
     (state IN ('approved','rejected') AND reviewed_at IS NOT NULL AND review_reason<>'')));
DROP TABLE merchant_sol_refund_attempt;
