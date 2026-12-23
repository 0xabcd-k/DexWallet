ALTER TABLE chain_sol_surplus_return DROP CHECK ck_sol_surplus_case;
ALTER TABLE chain_sol_surplus_return
 MODIFY COLUMN asset_id VARCHAR(96) NOT NULL DEFAULT 'solana-devnet:sol',
 ADD CONSTRAINT ck_sol_surplus_case CHECK (
    responsibility IN ('payer','platform') AND charged_atoms>=0 AND (asset_id IN ('solana-devnet:sol','solana-devnet:usdc') OR asset_id REGEXP '^solana-devnet:usdt:[1-9A-HJ-NP-Za-km-z]{32,44}$')
    AND state IN ('ready','paying','fee_review','returned','residual')
    AND (state='ready' OR payout_id IS NOT NULL)
    AND pending_atoms REGEXP '^(0|[1-9][0-9]{0,19})$'
    AND (state='returned')=(pending_atoms='0'));

ALTER TABLE chain_sol_surplus_attempt DROP CHECK ck_surplus_attempt_pricing;
ALTER TABLE chain_sol_surplus_attempt
 RENAME COLUMN usdc_usd TO token_usd,
 ADD CONSTRAINT ck_surplus_attempt_pricing CHECK (quoted_funding>=0 AND ((sol_usd='' AND token_usd='' AND quoted_funding=0) OR (sol_usd<>'' AND token_usd<>'')));

ALTER TABLE chain_sol_surplus_consent DROP CHECK ck_surplus_consent_pricing;
ALTER TABLE chain_sol_surplus_consent
 RENAME COLUMN usdc_usd TO token_usd,
 ADD CONSTRAINT ck_surplus_consent_pricing CHECK (quoted_funding>=0 AND ((sol_usd='' AND token_usd='' AND quoted_funding=0) OR (sol_usd<>'' AND token_usd<>'')));
