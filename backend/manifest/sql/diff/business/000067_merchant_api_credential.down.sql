CREATE TABLE `merchant_credential_rollback_guard` (`used` BIGINT NOT NULL CHECK (`used`=0));
INSERT INTO `merchant_credential_rollback_guard` SELECT COUNT(*) FROM `merchant_api_credential`;
DROP TABLE `merchant_credential_rollback_guard`;
DROP TABLE `merchant_api_credential`;
