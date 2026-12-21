ALTER TABLE merchant_sol_settlement
  DROP CHECK ck_sol_settlement_terms,
  ADD COLUMN `net_token_atoms` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `usd_per_token` varchar(80) NOT NULL DEFAULT '',
  ADD COLUMN `funding_cap_lamports` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `funded_lamports` bigint NOT NULL DEFAULT 0,
  ADD CONSTRAINT ck_sol_settlement_terms CHECK (
    amount_usd>0 AND ((net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0)
      OR (net_lamports=0 AND net_token_atoms>0 AND usd_per_token<>'' AND funding_cap_lamports>=0)) AND fee_cap_lamports>0 AND sender<>recipient
    AND ((asset_id='solana-devnet:sol' AND net_lamports>0 AND funded_lamports=0)
      OR (asset_id='solana-devnet:usdc' AND net_token_atoms>0 AND funded_lamports>=0 AND (funded_lamports=0 OR state='settled'))));

ALTER TABLE merchant_sol_settlement_quote
  DROP CHECK ck_sol_settlement_quote,
  ADD COLUMN `net_token_atoms` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `usd_per_token` varchar(80) NOT NULL DEFAULT '',
  ADD COLUMN `funding_cap_lamports` bigint NOT NULL DEFAULT 0,
  ADD CONSTRAINT ck_sol_settlement_quote CHECK (previous_id>=0 AND ((net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0)
      OR (net_lamports=0 AND net_token_atoms>0 AND usd_per_token<>'' AND funding_cap_lamports>=0)) AND fee_cap_lamports>0
    AND fee_policy<>'' AND (accepted_at IS NULL OR accepted_at<expires_at));
