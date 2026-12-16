ALTER TABLE merchant_balance_refund ADD CONSTRAINT ck_balance_refund_rollback CHECK (attempt=0);
ALTER TABLE merchant_delivery ADD UNIQUE KEY uk_delivery_order (order_id);
ALTER TABLE merchant_delivery DROP FOREIGN KEY fk_delivery_refund, DROP CHECK ck_delivery_refund;
ALTER TABLE merchant_delivery DROP INDEX uk_delivery_order_version, DROP COLUMN refund_id, DROP COLUMN event_version;
ALTER TABLE merchant_payable DROP CHECK ck_merchant_refund_held;
ALTER TABLE merchant_payable DROP COLUMN refund_held_usd;
DROP TABLE merchant_balance_refund;
