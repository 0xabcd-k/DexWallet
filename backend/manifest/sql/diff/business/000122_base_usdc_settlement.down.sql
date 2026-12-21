ALTER TABLE merchant_sol_settlement
  DROP CHECK ck_sol_settlement_terms,
  ADD CONSTRAINT ck_sol_settlement_terms CHECK (amount_usd>0 AND sender<>recipient AND (
    (network='solana-devnet' AND net_wei=0 AND fee_cap_wei=0 AND usd_per_eth='' AND fee_cap_lamports>0 AND base_payout_id IS NULL
      AND used_fee_wei=0 AND network_fee_wei=0 AND request_fee_wei=0 AND (
       (asset_id='solana-devnet:sol' AND net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0 AND funded_lamports=0)
       OR ((asset_id='solana-devnet:usdc' OR asset_id LIKE 'solana-devnet:usdt:_%') AND net_lamports=0 AND net_token_atoms>0
         AND usd_per_token<>'' AND funding_cap_lamports>=0 AND funded_lamports>=0 AND (funded_lamports=0 OR state='settled'))))
    OR (network='base-sepolia' AND asset_id='base-sepolia:eth' AND net_lamports=0 AND fee_cap_lamports=0 AND net_token_atoms=0 AND usd_per_sol='' AND usd_per_token=''
      AND funding_cap_lamports=0 AND net_wei>0 AND fee_cap_wei>0 AND usd_per_eth<>''
      AND payout_id IS NULL AND request_fee_lamports=0 AND funded_lamports=0 AND used_fee_lamports=0 AND network_fee_lamports=0
      AND used_fee_wei>=0 AND network_fee_wei>=used_fee_wei AND request_fee_wei>=0))),
  DROP COLUMN `first_receipt_fee_wei`;

ALTER TABLE merchant_sol_settlement_quote
  DROP CHECK ck_sol_settlement_quote,
  ADD CONSTRAINT ck_sol_settlement_quote CHECK (previous_id>=0 AND (
    (net_wei=0 AND fee_cap_wei=0 AND usd_per_eth='' AND fee_cap_lamports>0
      AND ((net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0)
       OR (net_lamports=0 AND net_token_atoms>0 AND usd_per_token<>'' AND funding_cap_lamports>=0)))
    OR (net_lamports=0 AND fee_cap_lamports=0 AND net_token_atoms=0 AND usd_per_sol='' AND usd_per_token=''
      AND funding_cap_lamports=0 AND net_wei>0 AND fee_cap_wei>0 AND usd_per_eth<>''))
    AND fee_policy<>'' AND (accepted_at IS NULL OR accepted_at<expires_at)),
  DROP COLUMN `first_receipt_fee_wei`;
