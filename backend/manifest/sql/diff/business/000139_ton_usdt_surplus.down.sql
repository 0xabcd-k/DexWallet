ALTER TABLE chain_ton_surplus_return ADD CONSTRAINT ck_no_jetton_surplus_138 CHECK (asset_id='ton-testnet:ton');
ALTER TABLE chain_ton_surplus_return DROP CHECK ck_ton_surplus_return, DROP CHECK ck_no_jetton_surplus_138;
ALTER TABLE chain_ton_surplus_return
 RENAME COLUMN pending_atoms TO pending_nano,
 RENAME COLUMN charged_atoms TO charged_nano,
 DROP COLUMN asset_id,
 ADD CONSTRAINT ck_ton_surplus_return CHECK (
    responsibility IN ('payer','platform') AND state IN ('ready','paying','fee_review','returned','residual')
    AND (state='ready' OR intent_id IS NOT NULL)
    AND pending_nano>=0 AND charged_nano>=0 AND (state='returned')=(pending_nano=0));
ALTER TABLE chain_ton_surplus_attempt DROP CHECK ck_ton_surplus_attempt;
ALTER TABLE chain_ton_surplus_attempt
 RENAME COLUMN gross_atoms TO gross_nano,
 RENAME COLUMN prior_atoms TO prior_nano,
 RENAME COLUMN estimated_gain_atoms TO estimated_gain_nano,
 RENAME COLUMN gain_atoms TO gain_nano,
 DROP COLUMN ton_usd,
 DROP COLUMN usdt_usd,
 DROP COLUMN estimated_fee_nano,
 DROP COLUMN estimated_funding_nano,
 DROP COLUMN funding_nano,
 DROP COLUMN jetton_evidence,
 ADD CONSTRAINT ck_ton_surplus_attempt CHECK (
    previous_id>=0 AND valid_until>0 AND CHAR_LENGTH(quote_idx)=32 AND CHAR_LENGTH(sponsor)=66 AND CHAR_LENGTH(public_key)=64
    AND gross_nano>0 AND prior_nano>=0 AND budget_nano>0 AND estimated_gain_nano>0 AND estimated_gain_nano<=gross_nano
    AND (intent_id IS NULL OR CHAR_LENGTH(wallet_signature)=128)
    AND (actual_nano IS NULL OR (intent_id IS NOT NULL AND actual_nano>=0))
    AND storage_nano>=0 AND gain_nano>=0 AND fee_bearer IN ('','payer','platform')
    AND (actual_nano IS NOT NULL OR (failure_json IS NULL AND fee_bearer='' AND gain_nano=0))
    AND (failure_json IS NULL OR gain_nano=0));
