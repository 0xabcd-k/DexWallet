ALTER TABLE merchant_sol_settlement
  DROP CHECK ck_sol_settlement_terms,
  ADD CONSTRAINT ck_sol_settlement_terms CHECK (amount_usd>0 AND sender<>recipient AND (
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
      AND used_fee_wei>=0 AND network_fee_wei>=used_fee_wei AND request_fee_wei>=0))),
  DROP CHECK ck_sol_settlement_request,
  ADD CONSTRAINT ck_sol_settlement_request CHECK (
    (state NOT IN ('approved','requested','paying','fee_review','retry_ready','settled','failed') OR accepted_quote_id IS NOT NULL) AND
    ((state IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NOT NULL AND (request_fee_lamports>0 OR request_fee_wei>0)) OR
     (state NOT IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NULL AND request_fee_lamports=0 AND request_fee_wei=0))),
  DROP CHECK ck_sol_settlement_execution,
  ADD CONSTRAINT ck_sol_settlement_execution CHECK (
    (state IN ('paying','fee_review','retry_ready','settled','failed') AND (payout_id IS NOT NULL OR base_payout_id IS NOT NULL) AND payout_signature<>'') OR
    (state NOT IN ('paying','fee_review','retry_ready','settled','failed') AND payout_id IS NULL AND base_payout_id IS NULL AND payout_signature='')),
  DROP FOREIGN KEY fk_settlement_nile_payout,
  DROP INDEX uk_nile_settlement_payout,
  DROP COLUMN `usd_per_trx`,
  DROP COLUMN `net_sun`,
  DROP COLUMN `fee_cap_sun`,
  DROP COLUMN `estimated_fee_sun`,
  DROP COLUMN `activation_fee_sun`,
  DROP COLUMN `first_receipt_fee_sun`,
  DROP COLUMN `request_fee_sun`,
  DROP COLUMN `used_fee_sun`,
  DROP COLUMN `network_fee_sun`,
  DROP COLUMN `tron_payout_id`;

ALTER TABLE merchant_sol_settlement_quote
  DROP CHECK ck_sol_settlement_quote,
  ADD CONSTRAINT ck_sol_settlement_quote CHECK (previous_id>=0 AND (
    (net_wei=0 AND first_receipt_fee_wei=0 AND fee_cap_wei=0 AND usd_per_eth='' AND fee_cap_lamports>0
      AND ((net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0)
       OR (net_lamports=0 AND net_token_atoms>0 AND usd_per_token<>'' AND funding_cap_lamports>=0)))
    OR (net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol='' AND funding_cap_lamports=0
      AND fee_cap_wei>0 AND usd_per_eth<>'' AND (
        (net_wei>0 AND net_token_atoms=0 AND usd_per_token='' AND first_receipt_fee_wei=0 AND fee_policy='base_eth_actual_shared_v1')
        OR (net_wei=0 AND net_token_atoms>0 AND usd_per_token<>'' AND first_receipt_fee_wei BETWEEN 0 AND fee_cap_wei AND fee_policy='base_usdc_actual_shared_v1'))))
    AND fee_policy<>'' AND (accepted_at IS NULL OR accepted_at<expires_at)),
  DROP COLUMN `usd_per_trx`,
  DROP COLUMN `net_sun`,
  DROP COLUMN `fee_cap_sun`,
  DROP COLUMN `estimated_fee_sun`,
  DROP COLUMN `activation_fee_sun`,
  DROP COLUMN `first_receipt_fee_sun`;

DROP TABLE merchant_nile_settlement_attempt;
