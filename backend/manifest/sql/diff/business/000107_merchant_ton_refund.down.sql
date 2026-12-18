ALTER TABLE merchant_ton_refund ADD CONSTRAINT ck_ton_refund_rollback CHECK (state='quoted');
ALTER TABLE merchant_delivery DROP FOREIGN KEY fk_delivery_ton, DROP CHECK ck_delivery_ton_source;
ALTER TABLE merchant_delivery DROP COLUMN ton_refund_id,
 ADD CONSTRAINT ck_delivery_refund_source CHECK (
 (event_version=1 AND refund_id IS NULL AND sol_refund_id IS NULL AND base_refund_id IS NULL) OR
 (event_version=2 AND order_id IS NOT NULL AND (refund_id IS NOT NULL)+(sol_refund_id IS NOT NULL)+(base_refund_id IS NOT NULL)=1));
DROP TABLE merchant_ton_refund_fee;
DROP TABLE merchant_ton_refund_attempt;
DROP TABLE merchant_ton_refund;
