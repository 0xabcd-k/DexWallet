ALTER TABLE `usd_withdrawal`
    DROP CHECK `ck_withdrawal_gas_rate`,
    ADD CONSTRAINT `ck_withdrawal_gas_rate` CHECK ((`asset_id`='solana-devnet:sol' AND `gas_usd_per_coin` IS NULL) OR (`asset_id`='solana-devnet:usdc' AND `gas_usd_per_coin` IS NOT NULL AND `gas_usd_per_coin`>0));
