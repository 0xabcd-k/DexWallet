ALTER TABLE chain_base_surplus_return DROP CHECK ck_base_surplus_return;
ALTER TABLE chain_base_surplus_return
 RENAME COLUMN pending_wei TO pending_atoms,
 RENAME COLUMN charged_wei TO charged_atoms,
 ADD COLUMN asset_id VARCHAR(32) NOT NULL DEFAULT 'base-sepolia:eth' AFTER event_id,
 ADD CONSTRAINT ck_base_surplus_return CHECK (
    asset_id IN ('base-sepolia:eth','base-sepolia:usdc') AND
    responsibility IN ('payer','platform') AND state IN ('ready','paying','fee_review','returned','residual')
    AND (state='ready' OR payout_id IS NOT NULL)
    AND pending_atoms REGEXP '^(0|[1-9][0-9]{0,77})$' AND charged_atoms REGEXP '^(0|[1-9][0-9]{0,77})$'
    AND (state='returned')=(pending_atoms='0'));
ALTER TABLE chain_base_surplus_attempt DROP CHECK ck_base_surplus_attempt;
ALTER TABLE chain_base_surplus_attempt
 RENAME COLUMN gross_wei TO gross_atoms,
 RENAME COLUMN prior_wei TO prior_atoms,
 ADD COLUMN eth_usd VARCHAR(64) NOT NULL DEFAULT '' AFTER prior_atoms,
 ADD COLUMN usdc_usd VARCHAR(64) NOT NULL DEFAULT '' AFTER eth_usd,
 ADD CONSTRAINT ck_base_surplus_attempt CHECK (
    (eth_usd='')=(usdc_usd='') AND
    previous_id>=0 AND valid_until>0 AND CHAR_LENGTH(quote_idx)=32 AND CHAR_LENGTH(sponsor)=42
    AND gross_atoms REGEXP '^[1-9][0-9]{0,77}$' AND prior_atoms REGEXP '^(0|[1-9][0-9]{0,77})$'
    AND budget_wei REGEXP '^[1-9][0-9]{0,77}$' AND (actual_wei IS NULL OR actual_wei REGEXP '^(0|[1-9][0-9]{0,77})$')
    AND (payout_id IS NULL OR CHAR_LENGTH(wallet_signature)=132)
    AND (actual_wei IS NULL OR payout_id IS NOT NULL) AND fee_bearer IN ('','payer','platform')
    AND (actual_wei IS NOT NULL OR (failure_json IS NULL AND fee_bearer='')));
