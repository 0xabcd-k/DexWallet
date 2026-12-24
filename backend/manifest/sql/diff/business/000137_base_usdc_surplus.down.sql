ALTER TABLE chain_base_surplus_return ADD CONSTRAINT ck_no_usdc_surplus_136 CHECK (asset_id='base-sepolia:eth');
ALTER TABLE chain_base_surplus_return DROP CHECK ck_base_surplus_return;
ALTER TABLE chain_base_surplus_return
 RENAME COLUMN pending_atoms TO pending_wei,
 RENAME COLUMN charged_atoms TO charged_wei,
 DROP CHECK ck_no_usdc_surplus_136,
 DROP COLUMN asset_id,
 ADD CONSTRAINT ck_base_surplus_return CHECK (
    responsibility IN ('payer','platform') AND state IN ('ready','paying','fee_review','returned','residual')
    AND (state='ready' OR payout_id IS NOT NULL)
    AND pending_wei REGEXP '^(0|[1-9][0-9]{0,77})$' AND charged_wei REGEXP '^(0|[1-9][0-9]{0,77})$'
    AND (state='returned')=(pending_wei='0'));
ALTER TABLE chain_base_surplus_attempt DROP CHECK ck_base_surplus_attempt;
ALTER TABLE chain_base_surplus_attempt
 RENAME COLUMN gross_atoms TO gross_wei,
 RENAME COLUMN prior_atoms TO prior_wei,
 DROP COLUMN eth_usd,
 DROP COLUMN usdc_usd,
 ADD CONSTRAINT ck_base_surplus_attempt CHECK (
    previous_id>=0 AND valid_until>0 AND CHAR_LENGTH(quote_idx)=32 AND CHAR_LENGTH(sponsor)=42
    AND gross_wei REGEXP '^[1-9][0-9]{0,77}$' AND prior_wei REGEXP '^(0|[1-9][0-9]{0,77})$'
    AND budget_wei REGEXP '^[1-9][0-9]{0,77}$' AND (actual_wei IS NULL OR actual_wei REGEXP '^(0|[1-9][0-9]{0,77})$')
    AND (payout_id IS NULL OR CHAR_LENGTH(wallet_signature)=132)
    AND (actual_wei IS NULL OR payout_id IS NOT NULL) AND fee_bearer IN ('','payer','platform')
    AND (actual_wei IS NOT NULL OR (failure_json IS NULL AND fee_bearer='')));
