-- Never discard a Base attempt, authorization or transaction during downgrade.
ALTER TABLE chain_receipt_shortfall ADD CONSTRAINT ck_no_base_shortfall CHECK (network='solana-devnet');
ALTER TABLE chain_receipt_shortfall
    DROP CHECK ck_no_base_shortfall,
    RENAME TO chain_sol_shortfall,
    MODIFY wallet_signature VARCHAR(88) NOT NULL DEFAULT '',
    DROP COLUMN network,
    DROP COLUMN base_wire,
    DROP COLUMN actual_fee_wei;

ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'sol_shortfall_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return', 'combined_return_ata', 'combined_base_principal', 'combined_base_return', 'combined_ton_principal', 'combined_ton_return'));
