ALTER TABLE chain_sol_surplus_return ADD CONSTRAINT ck_only_native_surplus CHECK (asset_id='solana-devnet:sol');
ALTER TABLE chain_sol_surplus_attempt DROP CHECK ck_surplus_attempt_pricing, DROP COLUMN sol_usd, DROP COLUMN usdc_usd, DROP COLUMN quoted_funding;
ALTER TABLE chain_sol_surplus_consent DROP CHECK ck_surplus_consent_pricing, DROP COLUMN sol_usd, DROP COLUMN usdc_usd, DROP COLUMN quoted_funding;
ALTER TABLE chain_sol_surplus_return DROP CHECK ck_only_native_surplus, DROP CHECK ck_sol_surplus_case;
ALTER TABLE chain_sol_surplus_return
 DROP COLUMN asset_id,
 RENAME COLUMN charged_atoms TO charged_lamports,
 ADD CONSTRAINT ck_sol_surplus_case CHECK (
    responsibility IN ('payer','platform') AND charged_lamports>=0
    AND state IN ('ready','paying','fee_review','returned','residual')
    AND (state='ready' OR payout_id IS NOT NULL)
    AND pending_atoms REGEXP '^(0|[1-9][0-9]{0,19})$'
    AND (state='returned')=(pending_atoms='0'));
