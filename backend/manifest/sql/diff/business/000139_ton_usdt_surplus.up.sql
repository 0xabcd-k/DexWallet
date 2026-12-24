ALTER TABLE chain_ton_surplus_return DROP CHECK ck_ton_surplus_return;
ALTER TABLE chain_ton_surplus_return
 RENAME COLUMN pending_nano TO pending_atoms,
 RENAME COLUMN charged_nano TO charged_atoms,
 ADD COLUMN asset_id VARCHAR(100) NOT NULL DEFAULT 'ton-testnet:ton' AFTER event_id,
 ADD CONSTRAINT ck_ton_surplus_return CHECK (
    asset_id IN ('ton-testnet:ton','ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e') AND
    responsibility IN ('payer','platform') AND state IN ('ready','paying','fee_review','returned','residual')
    AND (state='ready' OR intent_id IS NOT NULL)
    AND pending_atoms>=0 AND charged_atoms>=0 AND (state='returned')=(pending_atoms=0));
ALTER TABLE chain_ton_surplus_attempt DROP CHECK ck_ton_surplus_attempt;
ALTER TABLE chain_ton_surplus_attempt
 RENAME COLUMN gross_nano TO gross_atoms,
 RENAME COLUMN prior_nano TO prior_atoms,
 RENAME COLUMN estimated_gain_nano TO estimated_gain_atoms,
 RENAME COLUMN gain_nano TO gain_atoms,
 ADD COLUMN ton_usd VARCHAR(64) NOT NULL DEFAULT '' AFTER prior_atoms,
 ADD COLUMN usdt_usd VARCHAR(64) NOT NULL DEFAULT '' AFTER ton_usd,
 ADD COLUMN estimated_fee_nano BIGINT NOT NULL DEFAULT 0 AFTER usdt_usd,
 ADD COLUMN estimated_funding_nano BIGINT NOT NULL DEFAULT 0 AFTER estimated_fee_nano,
 ADD COLUMN funding_nano BIGINT NOT NULL DEFAULT 0 AFTER storage_nano,
 ADD COLUMN jetton_evidence MEDIUMTEXT NULL AFTER funding_nano,
 ADD CONSTRAINT ck_ton_surplus_attempt CHECK (
    (ton_usd='')=(usdt_usd='') AND estimated_fee_nano>=0 AND estimated_funding_nano>=0
    AND estimated_fee_nano+estimated_funding_nano<=budget_nano AND funding_nano>=0
    AND (ton_usd<>'' OR (estimated_fee_nano=0 AND estimated_funding_nano=0 AND funding_nano=0 AND jetton_evidence IS NULL))
    AND (actual_nano IS NOT NULL OR (funding_nano=0 AND jetton_evidence IS NULL)) AND
    previous_id>=0 AND valid_until>0 AND CHAR_LENGTH(quote_idx)=32 AND CHAR_LENGTH(sponsor)=66 AND CHAR_LENGTH(public_key)=64
    AND gross_atoms>0 AND prior_atoms>=0 AND budget_nano>0 AND estimated_gain_atoms>0 AND estimated_gain_atoms<=gross_atoms
    AND (intent_id IS NULL OR CHAR_LENGTH(wallet_signature)=128)
    AND (actual_nano IS NULL OR (intent_id IS NOT NULL AND actual_nano>=0))
    AND storage_nano>=0 AND gain_atoms>=0 AND fee_bearer IN ('','payer','platform')
    AND (actual_nano IS NOT NULL OR (failure_json IS NULL AND fee_bearer='' AND gain_atoms=0))
    AND (failure_json IS NULL OR gain_atoms=0));
