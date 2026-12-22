ALTER TABLE merchant_sol_settlement
  ADD COLUMN `estimated_funding_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `actual_funding_nano` bigint NOT NULL DEFAULT 0,
  DROP CHECK ck_sol_settlement_terms,
  ADD CONSTRAINT ck_sol_settlement_terms CHECK (amount_usd>0 AND sender<>recipient AND ((usd_per_ton='' AND estimated_funding_nano=0 AND actual_funding_nano=0 AND sent_nano=0 AND estimated_gain_nano=0 AND fee_cap_nano=0 AND estimated_fee_nano=0
     AND ton_public_key='' AND used_fee_nano=0 AND network_fee_nano=0 AND request_fee_nano=0
     AND actual_gain_nano=0 AND platform_storage_nano=0 AND ton_intent_id IS NULL AND (
    (energy_limit_sun=0 AND estimated_energy_sun=0 AND usd_per_trx='' AND net_sun=0 AND fee_cap_sun=0 AND estimated_fee_sun=0
      AND activation_fee_sun=0 AND first_receipt_fee_sun=0 AND request_fee_sun=0 AND used_fee_sun=0 AND network_fee_sun=0 AND tron_payout_id IS NULL AND (
      (network='solana-devnet' AND net_wei=0 AND first_receipt_fee_wei=0 AND fee_cap_wei=0 AND usd_per_eth='' AND fee_cap_lamports>0 AND base_payout_id IS NULL
        AND used_fee_wei=0 AND network_fee_wei=0 AND request_fee_wei=0 AND (
         (asset_id='solana-devnet:sol' AND net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0 AND funded_lamports=0)
         OR ((asset_id='solana-devnet:usdc' OR asset_id LIKE 'solana-devnet:usdt:_%') AND net_lamports=0 AND net_token_atoms>0
           AND usd_per_token<>'' AND funding_cap_lamports>=0 AND funded_lamports>=0 AND (funded_lamports=0 OR state='settled'))))
      OR (network='base-sepolia' AND net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol=''
        AND funding_cap_lamports=0 AND fee_cap_wei>0 AND usd_per_eth<>'' AND (
          (asset_id='base-sepolia:eth' AND net_wei>0 AND net_token_atoms=0 AND usd_per_token='' AND first_receipt_fee_wei=0)
          OR (asset_id='base-sepolia:usdc' AND net_wei=0 AND net_token_atoms>0 AND usd_per_token<>'' AND first_receipt_fee_wei BETWEEN 0 AND fee_cap_wei))
        AND payout_id IS NULL AND request_fee_lamports=0 AND funded_lamports=0 AND used_fee_lamports=0 AND network_fee_lamports=0
        AND used_fee_wei>=0 AND network_fee_wei>=used_fee_wei AND request_fee_wei>=0)))
    OR (network='tron-nile' AND payout_id IS NULL AND base_payout_id IS NULL
      AND request_fee_wei=0 AND used_fee_wei=0 AND network_fee_wei=0 AND request_fee_lamports=0
      AND used_fee_lamports=0 AND network_fee_lamports=0 AND funded_lamports=0
      AND used_fee_sun>=0 AND network_fee_sun>=used_fee_sun AND request_fee_sun>=0
      AND net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol=''
      AND funding_cap_lamports=0 AND net_wei=0 AND fee_cap_wei=0 AND first_receipt_fee_wei=0 AND usd_per_eth=''
      AND fee_cap_sun>0 AND usd_per_trx<>'' AND estimated_fee_sun BETWEEN 0 AND fee_cap_sun
      AND ((asset_id='tron-nile:trx' AND net_sun>0 AND net_token_atoms=0 AND usd_per_token=''
        AND energy_limit_sun=0 AND estimated_energy_sun=0 AND activation_fee_sun BETWEEN 0 AND estimated_fee_sun
        AND first_receipt_fee_sun BETWEEN 0 AND estimated_fee_sun)
       OR (asset_id='tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn' AND net_sun=0 AND net_token_atoms>0 AND usd_per_token<>'' AND activation_fee_sun=0
        AND energy_limit_sun>0 AND energy_limit_sun<fee_cap_sun AND estimated_energy_sun BETWEEN 0 AND energy_limit_sun
        AND first_receipt_fee_sun BETWEEN 0 AND estimated_energy_sun
        AND estimated_fee_sun-estimated_energy_sun BETWEEN 0 AND fee_cap_sun-energy_limit_sun)))))
    OR (usd_per_ton<>''
     AND fee_cap_nano>0 AND estimated_fee_nano BETWEEN 0 AND fee_cap_nano
     AND net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol=''
     AND funding_cap_lamports=0 AND net_wei=0 AND fee_cap_wei=0 AND first_receipt_fee_wei=0 AND usd_per_eth=''
     AND energy_limit_sun=0 AND estimated_energy_sun=0 AND usd_per_trx='' AND net_sun=0 AND fee_cap_sun=0
     AND estimated_fee_sun=0 AND activation_fee_sun=0 AND first_receipt_fee_sun=0
     AND network='ton-testnet' AND payout_id IS NULL AND base_payout_id IS NULL AND tron_payout_id IS NULL
     AND request_fee_wei=0 AND used_fee_wei=0 AND network_fee_wei=0 AND request_fee_lamports=0
     AND used_fee_lamports=0 AND network_fee_lamports=0 AND funded_lamports=0 AND request_fee_sun=0 AND used_fee_sun=0 AND network_fee_sun=0
     AND used_fee_nano>=0 AND network_fee_nano>=0 AND network_fee_nano>=used_fee_nano-actual_funding_nano AND request_fee_nano>=0 AND platform_storage_nano>=0
     AND (
       (asset_id='ton-testnet:ton' AND sent_nano>0 AND estimated_gain_nano BETWEEN 1 AND sent_nano
        AND net_token_atoms=0 AND usd_per_token='' AND estimated_funding_nano=0 AND actual_funding_nano=0
        AND ((state='settled' AND actual_gain_nano>0) OR (state<>'settled' AND actual_gain_nano=0)))
       OR (asset_id='ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e' AND sent_nano=0 AND estimated_gain_nano=0 AND actual_gain_nano=0
        AND net_token_atoms>0 AND usd_per_token<>'' AND estimated_funding_nano BETWEEN 0 AND fee_cap_nano-estimated_fee_nano
        AND actual_funding_nano>=0 AND (actual_funding_nano=0 OR state='settled'))))));

ALTER TABLE merchant_sol_settlement_quote
  ADD COLUMN `estimated_funding_nano` bigint NOT NULL DEFAULT 0,
  DROP CHECK ck_sol_settlement_quote,
  ADD CONSTRAINT ck_sol_settlement_quote CHECK (previous_id>=0 AND ((usd_per_ton='' AND estimated_funding_nano=0 AND sent_nano=0 AND estimated_gain_nano=0 AND fee_cap_nano=0 AND estimated_fee_nano=0 AND (
    (energy_limit_sun=0 AND estimated_energy_sun=0 AND usd_per_trx='' AND net_sun=0 AND fee_cap_sun=0 AND estimated_fee_sun=0
      AND activation_fee_sun=0 AND first_receipt_fee_sun=0 AND (
      (net_wei=0 AND first_receipt_fee_wei=0 AND fee_cap_wei=0 AND usd_per_eth='' AND fee_cap_lamports>0
        AND ((net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0)
         OR (net_lamports=0 AND net_token_atoms>0 AND usd_per_token<>'' AND funding_cap_lamports>=0)))
      OR (net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol='' AND funding_cap_lamports=0
        AND fee_cap_wei>0 AND usd_per_eth<>'' AND (
          (net_wei>0 AND net_token_atoms=0 AND usd_per_token='' AND first_receipt_fee_wei=0 AND fee_policy='base_eth_actual_shared_v1')
          OR (net_wei=0 AND net_token_atoms>0 AND usd_per_token<>'' AND first_receipt_fee_wei BETWEEN 0 AND fee_cap_wei AND fee_policy='base_usdc_actual_shared_v1')))))
    OR (net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol=''
      AND funding_cap_lamports=0 AND net_wei=0 AND fee_cap_wei=0 AND first_receipt_fee_wei=0 AND usd_per_eth=''
      AND fee_cap_sun>0 AND usd_per_trx<>'' AND estimated_fee_sun BETWEEN 0 AND fee_cap_sun
      AND ((fee_policy='nile_trx_actual_shared_v1' AND net_sun>0 AND net_token_atoms=0 AND usd_per_token=''
        AND energy_limit_sun=0 AND estimated_energy_sun=0 AND activation_fee_sun BETWEEN 0 AND estimated_fee_sun
        AND first_receipt_fee_sun BETWEEN 0 AND estimated_fee_sun)
       OR (fee_policy='nile_usdt_actual_shared_v1' AND net_sun=0 AND net_token_atoms>0 AND usd_per_token<>'' AND activation_fee_sun=0
        AND energy_limit_sun>0 AND energy_limit_sun<fee_cap_sun AND estimated_energy_sun BETWEEN 0 AND energy_limit_sun
        AND first_receipt_fee_sun BETWEEN 0 AND estimated_energy_sun
        AND estimated_fee_sun-estimated_energy_sun BETWEEN 0 AND fee_cap_sun-energy_limit_sun)))))
    OR (usd_per_ton<>''
     AND fee_cap_nano>0 AND estimated_fee_nano BETWEEN 0 AND fee_cap_nano
     AND net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol=''
     AND funding_cap_lamports=0 AND net_wei=0 AND fee_cap_wei=0 AND first_receipt_fee_wei=0 AND usd_per_eth=''
     AND energy_limit_sun=0 AND estimated_energy_sun=0 AND usd_per_trx='' AND net_sun=0 AND fee_cap_sun=0
     AND estimated_fee_sun=0 AND activation_fee_sun=0 AND first_receipt_fee_sun=0 AND (
       (fee_policy='ton_actual_shared_v1' AND sent_nano>0 AND estimated_gain_nano BETWEEN 1 AND sent_nano
        AND net_token_atoms=0 AND usd_per_token='' AND estimated_funding_nano=0)
       OR (fee_policy='ton_usdt_actual_shared_v1' AND sent_nano=0 AND estimated_gain_nano=0
        AND net_token_atoms>0 AND usd_per_token<>'' AND estimated_funding_nano BETWEEN 0 AND fee_cap_nano-estimated_fee_nano))))
    AND fee_policy<>'' AND (accepted_at IS NULL OR accepted_at<expires_at));

ALTER TABLE merchant_ton_settlement_attempt
  ADD COLUMN `funding_nano` bigint NOT NULL DEFAULT 0,
  ADD COLUMN `jetton_evidence` mediumtext NULL,
  DROP CHECK ck_ton_settlement_cost,
  ADD CONSTRAINT ck_ton_settlement_cost CHECK (budget_nano>0 AND storage_nano>=0 AND (platform_shortfall=0 OR merchant_nano=0) AND merchant_nano>=0 AND merchant_nano<=budget_nano
    AND funding_nano>=0 AND (funding_nano=0 OR jetton_evidence IS NOT NULL)
    AND (jetton_evidence IS NULL OR (failure_json IS NULL AND actual_nano IS NOT NULL))
    AND ((actual_nano IS NULL AND merchant_nano=0) OR (actual_nano IS NOT NULL AND actual_nano>=0 AND actual_nano>=merchant_nano-funding_nano)));
