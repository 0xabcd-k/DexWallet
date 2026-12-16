ALTER TABLE merchant_sol_refund ADD CONSTRAINT ck_sol_token_refund_rollback
  CHECK (asset_id IN ('solana-devnet:sol','solana-devnet:usdc'));
ALTER TABLE merchant_sol_refund DROP CHECK ck_sol_refund_asset, DROP CHECK ck_sol_token_refund_rollback;
ALTER TABLE merchant_sol_refund
  DROP COLUMN asset_id,
  RENAME COLUMN principal_token_atoms TO principal_usdc_atoms,
  RENAME COLUMN usd_per_token TO usd_per_usdc;
ALTER TABLE merchant_sol_refund
  ADD CONSTRAINT ck_sol_refund_terms CHECK (fee_cap_lamports>0 AND principal_usd>0 AND fee_cap_usd>=0 AND sender<>recipient AND
    funding_cap_lamports>=0 AND funding_cap_usd>=0 AND charged_funding_usd BETWEEN 0 AND funding_cap_usd AND (state='refunded' OR charged_funding_usd=0) AND
    ((principal_lamports>0 AND principal_usdc_atoms=0 AND usd_per_usdc='' AND funding_cap_lamports=0 AND funding_cap_usd=0) OR
     (principal_lamports=0 AND principal_usdc_atoms>0 AND usd_per_usdc<>'')));
