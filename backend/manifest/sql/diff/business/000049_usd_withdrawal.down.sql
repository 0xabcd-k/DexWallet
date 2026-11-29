CREATE TABLE `usd_withdrawal_rollback_guard` (`accepted_count` BIGINT NOT NULL CHECK (`accepted_count` = 0));
INSERT INTO `usd_withdrawal_rollback_guard` SELECT COUNT(*) FROM `usd_withdrawal` WHERE hold_id IS NOT NULL;
DROP TABLE `usd_withdrawal_rollback_guard`;
DROP TABLE `usd_withdrawal`;
