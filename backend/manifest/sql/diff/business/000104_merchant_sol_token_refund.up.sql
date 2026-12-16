ALTER TABLE merchant_sol_refund DROP CHECK ck_sol_refund_terms;
ALTER TABLE merchant_sol_refund
  ADD COLUMN asset_id varchar(96) NULL FIRST,
  RENAME COLUMN principal_usdc_atoms TO principal_token_atoms,
  RENAME COLUMN usd_per_usdc TO usd_per_token;
UPDATE merchant_sol_refund SET asset_id=IF(principal_token_atoms>0,'solana-devnet:usdc','solana-devnet:sol');
ALTER TABLE merchant_sol_refund
  MODIFY COLUMN asset_id varchar(96) NOT NULL,
  ADD CONSTRAINT ck_sol_refund_asset CHECK (fee_cap_lamports>0 AND principal_usd>0 AND fee_cap_usd>=0 AND sender<>recipient AND
    funding_cap_lamports>=0 AND funding_cap_usd>=0 AND charged_funding_usd BETWEEN 0 AND funding_cap_usd AND (state='refunded' OR charged_funding_usd=0) AND
    ((asset_id='solana-devnet:sol' AND principal_lamports>0 AND principal_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0 AND funding_cap_usd=0) OR
     ((asset_id='solana-devnet:usdc' OR
       (asset_id LIKE 'solana-devnet:usdt:%' AND CHAR_LENGTH(SUBSTRING_INDEX(asset_id,':',-1)) BETWEEN 32 AND 44))
       AND principal_lamports=0 AND principal_token_atoms>0 AND usd_per_token<>'')));
