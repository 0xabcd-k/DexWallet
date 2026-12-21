ALTER TABLE merchant_sol_settlement
  DROP CHECK ck_sol_settlement_terms,
  ADD CONSTRAINT ck_sol_settlement_terms CHECK (
    amount_usd>0 AND ((net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0)
      OR (net_lamports=0 AND net_token_atoms>0 AND usd_per_token<>'' AND funding_cap_lamports>=0)) AND fee_cap_lamports>0 AND sender<>recipient
    AND ((asset_id='solana-devnet:sol' AND net_lamports>0 AND funded_lamports=0)
      OR ((asset_id='solana-devnet:usdc' OR asset_id LIKE 'solana-devnet:usdt:_%')
        AND net_token_atoms>0 AND funded_lamports>=0 AND (funded_lamports=0 OR state='settled'))));
