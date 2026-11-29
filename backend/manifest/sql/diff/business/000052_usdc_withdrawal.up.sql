ALTER TABLE `usd_withdrawal`
    ADD COLUMN `gas_usd_per_coin` DECIMAL(36,18) NULL AFTER `usd_per_coin`,
    ADD CONSTRAINT `ck_withdrawal_gas_rate` CHECK ((`asset_id`='solana-devnet:sol' AND `gas_usd_per_coin` IS NULL) OR (`asset_id`='solana-devnet:usdc' AND `gas_usd_per_coin` IS NOT NULL AND `gas_usd_per_coin`>0));
