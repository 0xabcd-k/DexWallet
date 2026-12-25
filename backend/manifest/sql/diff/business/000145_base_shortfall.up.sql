ALTER TABLE chain_sol_shortfall
    RENAME TO chain_receipt_shortfall,
    MODIFY wallet_signature VARCHAR(132) NOT NULL DEFAULT '',
    ADD network VARCHAR(32) NOT NULL DEFAULT 'solana-devnet' AFTER tx_signature,
    ADD base_wire TEXT NULL AFTER network,
    ADD actual_fee_wei VARCHAR(78) NULL AFTER base_wire;

ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'sol_shortfall_fee', 'base_shortfall_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return', 'combined_return_ata', 'combined_base_principal', 'combined_base_return', 'combined_ton_principal', 'combined_ton_return'));
