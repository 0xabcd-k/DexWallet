CREATE TABLE `merchant_payment_rollback_guard` (`used` bigint NOT NULL CHECK (`used`=0));
INSERT INTO `merchant_payment_rollback_guard` SELECT (SELECT COUNT(*) FROM merchant_balance_payment)+(SELECT COUNT(*) FROM merchant_payable)+(SELECT COUNT(*) FROM merchant_order WHERE state='paid');
DROP TABLE `merchant_payment_rollback_guard`;
ALTER TABLE `merchant_order` DROP CHECK `ck_merchant_order_state`, ADD CONSTRAINT `ck_merchant_order_state` CHECK (`state` IN ('open','closed'));
DROP TABLE merchant_balance_payment;
DROP TABLE merchant_payable;
