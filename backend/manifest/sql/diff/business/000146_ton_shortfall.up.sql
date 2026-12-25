ALTER TABLE chain_receipt_shortfall
    ADD ton_order_signature CHAR(128) NULL AFTER actual_fee_wei,
    ADD ton_auth_hash CHAR(64) NULL AFTER ton_order_signature,
    ADD ton_platform_signature CHAR(128) NULL AFTER ton_auth_hash,
    ADD ton_receive_hash CHAR(64) NULL AFTER ton_platform_signature,
    ADD ton_fee_nano BIGINT NULL AFTER ton_receive_hash,
    ADD ton_storage_nano BIGINT NULL AFTER ton_fee_nano,
    ADD ton_sender_paid_nano BIGINT NULL AFTER ton_storage_nano,
    ADD UNIQUE KEY uk_shortfall_ton_auth (ton_auth_hash),
    ADD UNIQUE KEY uk_shortfall_ton_receive (ton_receive_hash);

ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'sol_shortfall_fee', 'base_shortfall_fee', 'ton_shortfall_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return', 'combined_return_ata', 'combined_base_principal', 'combined_base_return', 'combined_ton_principal', 'combined_ton_return'));
