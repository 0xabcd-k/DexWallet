CREATE TABLE `checkout_return_rollback_guard` (`used` BIGINT NOT NULL CHECK (`used`=0));
INSERT INTO `checkout_return_rollback_guard`
  SELECT EXISTS(SELECT 1 FROM merchant_checkout_return) OR EXISTS(SELECT 1 FROM merchant_order WHERE return_version<>0);
DROP TABLE `checkout_return_rollback_guard`;
ALTER TABLE `merchant_order` DROP COLUMN `return_version`;
DROP TABLE `merchant_checkout_return`;
