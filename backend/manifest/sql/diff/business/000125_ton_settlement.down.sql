ALTER TABLE merchant_sol_settlement
  DROP CHECK ck_sol_settlement_terms,
  ADD CONSTRAINT ck_sol_settlement_terms CHECK (amount_usd>0 AND sender<>recipient AND (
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
        AND estimated_fee_sun-estimated_energy_sun BETWEEN 0 AND fee_cap_sun-energy_limit_sun))))),
  DROP CHECK ck_sol_settlement_request,
  ADD CONSTRAINT ck_sol_settlement_request CHECK (
    (state NOT IN ('approved','requested','paying','fee_review','retry_ready','settled','failed') OR accepted_quote_id IS NOT NULL) AND
    ((state IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NOT NULL AND (request_fee_lamports>0 OR request_fee_wei>0 OR request_fee_sun>0)) OR
     (state NOT IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NULL AND request_fee_lamports=0 AND request_fee_wei=0 AND request_fee_sun=0))),
  DROP CHECK ck_sol_settlement_execution,
  ADD CONSTRAINT ck_sol_settlement_execution CHECK (
    (state IN ('paying','fee_review','retry_ready','settled','failed') AND (payout_id IS NOT NULL OR base_payout_id IS NOT NULL OR tron_payout_id IS NOT NULL) AND payout_signature<>'') OR
    (state NOT IN ('paying','fee_review','retry_ready','settled','failed') AND payout_id IS NULL AND base_payout_id IS NULL AND tron_payout_id IS NULL AND payout_signature='')),
  DROP FOREIGN KEY fk_settlement_ton_intent,
  DROP INDEX uk_ton_settlement_intent,
  DROP COLUMN `usd_per_ton`,
  DROP COLUMN `sent_nano`,
  DROP COLUMN `estimated_gain_nano`,
  DROP COLUMN `fee_cap_nano`,
  DROP COLUMN `estimated_fee_nano`,
  DROP COLUMN `ton_public_key`,
  DROP COLUMN `used_fee_nano`,
  DROP COLUMN `network_fee_nano`,
  DROP COLUMN `request_fee_nano`,
  DROP COLUMN `actual_gain_nano`,
  DROP COLUMN `platform_storage_nano`,
  DROP COLUMN `ton_intent_id`;

ALTER TABLE merchant_sol_settlement_quote
  DROP CHECK ck_sol_settlement_quote,
  ADD CONSTRAINT ck_sol_settlement_quote CHECK (previous_id>=0 AND (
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
        AND estimated_fee_sun-estimated_energy_sun BETWEEN 0 AND fee_cap_sun-energy_limit_sun))))
    AND fee_policy<>'' AND (accepted_at IS NULL OR accepted_at<expires_at)),
  DROP COLUMN `usd_per_ton`,
  DROP COLUMN `sent_nano`,
  DROP COLUMN `estimated_gain_nano`,
  DROP COLUMN `fee_cap_nano`,
  DROP COLUMN `estimated_fee_nano`;

DROP TABLE merchant_ton_settlement_attempt;
