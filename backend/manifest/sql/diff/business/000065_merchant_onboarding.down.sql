CREATE TABLE `merchant_onboarding_rollback_guard` (`used` BIGINT NOT NULL CHECK (`used`=0));
INSERT INTO `merchant_onboarding_rollback_guard` SELECT COUNT(*) FROM `merchant_enterprise`;
DROP TABLE `merchant_onboarding_rollback_guard`;
DROP TABLE `merchant_application`;
DROP TABLE `merchant_profile`;
DROP TABLE `merchant_enterprise`;
