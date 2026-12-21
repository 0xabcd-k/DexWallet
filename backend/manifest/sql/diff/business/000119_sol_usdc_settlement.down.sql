ALTER TABLE merchant_sol_settlement
  DROP CHECK ck_sol_settlement_terms,
  ADD CONSTRAINT ck_sol_settlement_terms CHECK (
    amount_usd>0 AND net_lamports>0 AND fee_cap_lamports>0 AND sender<>recipient);
ALTER TABLE merchant_sol_settlement
  DROP COLUMN `net_token_atoms`,
  DROP COLUMN `usd_per_token`,
  DROP COLUMN `funding_cap_lamports`,
  DROP COLUMN `funded_lamports`;

ALTER TABLE merchant_sol_settlement_quote
  DROP CHECK ck_sol_settlement_quote,
  ADD CONSTRAINT ck_sol_settlement_quote CHECK (previous_id>=0 AND net_lamports>0 AND fee_cap_lamports>0
    AND fee_policy<>'' AND (accepted_at IS NULL OR accepted_at<expires_at));
ALTER TABLE merchant_sol_settlement_quote
  DROP COLUMN `net_token_atoms`,
  DROP COLUMN `usd_per_token`,
  DROP COLUMN `funding_cap_lamports`;
