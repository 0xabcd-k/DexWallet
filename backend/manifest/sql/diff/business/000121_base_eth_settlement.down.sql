ALTER TABLE merchant_sol_settlement
  DROP CHECK ck_sol_settlement_terms,
  ADD CONSTRAINT ck_sol_settlement_terms CHECK (
    amount_usd>0 AND ((net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0)
      OR (net_lamports=0 AND net_token_atoms>0 AND usd_per_token<>'' AND funding_cap_lamports>=0)) AND fee_cap_lamports>0 AND sender<>recipient
    AND ((asset_id='solana-devnet:sol' AND net_lamports>0 AND funded_lamports=0)
      OR ((asset_id='solana-devnet:usdc' OR asset_id LIKE 'solana-devnet:usdt:_%')
        AND net_token_atoms>0 AND funded_lamports>=0 AND (funded_lamports=0 OR state='settled')))),
  DROP CHECK ck_sol_settlement_request,
  ADD CONSTRAINT ck_sol_settlement_request CHECK (
    (state NOT IN ('approved','requested','paying','fee_review','retry_ready','settled','failed') OR accepted_quote_id IS NOT NULL) AND
    ((state IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NOT NULL AND request_fee_lamports>0) OR
     (state NOT IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NULL AND request_fee_lamports=0))),
  DROP CHECK ck_sol_settlement_execution,
  ADD CONSTRAINT ck_sol_settlement_execution CHECK (
    (state IN ('paying','fee_review','retry_ready','settled','failed') AND payout_id IS NOT NULL AND payout_signature<>'') OR
    (state NOT IN ('paying','fee_review','retry_ready','settled','failed') AND payout_id IS NULL AND payout_signature=''));

ALTER TABLE merchant_sol_settlement_quote
  DROP CHECK ck_sol_settlement_quote,
  ADD CONSTRAINT ck_sol_settlement_quote CHECK (previous_id>=0 AND ((net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0)
      OR (net_lamports=0 AND net_token_atoms>0 AND usd_per_token<>'' AND funding_cap_lamports>=0)) AND fee_cap_lamports>0
    AND fee_policy<>'' AND (accepted_at IS NULL OR accepted_at<expires_at));

DROP TABLE merchant_base_settlement_attempt;
ALTER TABLE merchant_sol_settlement DROP FOREIGN KEY fk_settlement_base_payout, DROP INDEX uk_base_settlement_payout;

ALTER TABLE merchant_sol_settlement
  DROP COLUMN `usd_per_eth`,
  DROP COLUMN `net_wei`,
  DROP COLUMN `fee_cap_wei`,
  DROP COLUMN `base_payout_id`,
  DROP COLUMN `request_fee_wei`,
  DROP COLUMN `used_fee_wei`,
  DROP COLUMN `network_fee_wei`;

ALTER TABLE merchant_sol_settlement_quote
  DROP COLUMN `usd_per_eth`,
  DROP COLUMN `net_wei`,
  DROP COLUMN `fee_cap_wei`;
