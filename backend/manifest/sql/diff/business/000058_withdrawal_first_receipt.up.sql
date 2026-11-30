ALTER TABLE `usd_withdrawal`
    ADD COLUMN `first_receipt_fee_atoms` DECIMAL(65,0) NOT NULL DEFAULT 0 AFTER `fee_atoms`,
    ADD COLUMN `activation_fee_sun` BIGINT NOT NULL DEFAULT 0 AFTER `first_receipt_fee_atoms`,
    ADD COLUMN `create_ata` TINYINT NOT NULL DEFAULT 0 AFTER `activation_fee_sun`,
    ADD COLUMN `actual_ata_funding` BIGINT NULL AFTER `create_ata`,
    ADD CONSTRAINT `ck_withdrawal_first_receipt` CHECK (`first_receipt_fee_atoms` >= 0 AND `activation_fee_sun` >= 0 AND (`activation_fee_sun` = 0 OR (`asset_id` = 'tron-nile:trx' AND `activation_fee_sun` <= `fee_atoms`)) AND `create_ata` IN (0,1) AND (`create_ata` = 0 OR `asset_id` = 'solana-devnet:usdc' OR `asset_id` LIKE 'solana-devnet:usdt:%') AND ((`actual_ata_funding` IS NOT NULL) = (`create_ata` = 1 AND `status` = 'completed')) AND (`actual_ata_funding` IS NULL OR `actual_ata_funding` >= 0));
