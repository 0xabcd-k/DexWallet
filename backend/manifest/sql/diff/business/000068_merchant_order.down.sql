CREATE TABLE `merchant_order_rollback_guard` (`used` BIGINT NOT NULL CHECK (`used`=0));
INSERT INTO `merchant_order_rollback_guard` SELECT COUNT(*) FROM `merchant_order`;
DROP TABLE `merchant_order_rollback_guard`;
DROP TABLE `merchant_order`;
