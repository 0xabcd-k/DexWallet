ALTER TABLE `usd_withdrawal`
    ADD CONSTRAINT `ck_wd_legacy_rollback` CHECK (`first_receipt_fee_atoms` = 0 AND `create_ata` = 0 AND `activation_fee_sun` = 0);
ALTER TABLE `usd_withdrawal`
    DROP CHECK `ck_wd_legacy_rollback`,
    DROP CHECK `ck_withdrawal_first_receipt`,
    DROP COLUMN `activation_fee_sun`,
    DROP COLUMN `actual_ata_funding`,
    DROP COLUMN `create_ata`,
    DROP COLUMN `first_receipt_fee_atoms`;
