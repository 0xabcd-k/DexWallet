ALTER TABLE merchant_base_refund ADD CONSTRAINT ck_base_refund_rollback CHECK (state='quoted');
ALTER TABLE merchant_delivery DROP FOREIGN KEY fk_delivery_base, DROP CHECK ck_delivery_refund_source;
ALTER TABLE merchant_delivery DROP COLUMN base_refund_id,
 ADD CONSTRAINT ck_delivery_source CHECK (
 (event_version=1 AND refund_id IS NULL AND sol_refund_id IS NULL) OR
 (event_version=2 AND order_id IS NOT NULL AND ((refund_id IS NULL)<>(sol_refund_id IS NULL))));
DROP TABLE merchant_base_refund_fee;
DROP TABLE merchant_base_refund_attempt;
DROP TABLE merchant_base_refund;
