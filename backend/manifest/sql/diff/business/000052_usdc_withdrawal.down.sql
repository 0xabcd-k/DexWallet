ALTER TABLE `usd_withdrawal` ADD CONSTRAINT `ck_wd52_downgrade` CHECK (`asset_id`='solana-devnet:sol');
ALTER TABLE `usd_withdrawal`
    DROP CHECK `ck_wd52_downgrade`,
    DROP CHECK `ck_withdrawal_gas_rate`,
    DROP COLUMN `gas_usd_per_coin`;
