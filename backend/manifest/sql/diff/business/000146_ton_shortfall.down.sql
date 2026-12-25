-- Retain every TON authorization, including unresolved dispatches.
ALTER TABLE chain_receipt_shortfall ADD CONSTRAINT ck_no_ton_shortfall CHECK (network<>'ton-testnet');
ALTER TABLE chain_receipt_shortfall
    DROP CHECK ck_no_ton_shortfall,
    DROP INDEX uk_shortfall_ton_auth,
    DROP INDEX uk_shortfall_ton_receive,
    DROP COLUMN ton_order_signature,
    DROP COLUMN ton_auth_hash,
    DROP COLUMN ton_platform_signature,
    DROP COLUMN ton_receive_hash,
    DROP COLUMN ton_fee_nano,
    DROP COLUMN ton_storage_nano,
    DROP COLUMN ton_sender_paid_nano;

ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'sol_shortfall_fee', 'base_shortfall_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return', 'combined_return_ata', 'combined_base_principal', 'combined_base_return', 'combined_ton_principal', 'combined_ton_return'));
