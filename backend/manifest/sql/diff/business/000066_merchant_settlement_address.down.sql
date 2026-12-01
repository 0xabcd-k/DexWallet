CREATE TABLE `settlement_address_rollback_guard` (`used` BIGINT NOT NULL CHECK (`used`=0));
INSERT INTO `settlement_address_rollback_guard` SELECT COUNT(*) FROM `merchant_settlement_address`;
DROP TABLE `settlement_address_rollback_guard`;
DROP TABLE `merchant_settlement_address`;
