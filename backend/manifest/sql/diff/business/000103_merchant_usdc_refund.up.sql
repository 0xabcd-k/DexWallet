ALTER TABLE merchant_sol_refund
  ADD COLUMN `charged_funding_usd` decimal(20,2) NOT NULL DEFAULT 0 FIRST,
  ADD COLUMN `funding_cap_usd` decimal(20,2) NOT NULL DEFAULT 0 FIRST,
  ADD COLUMN `funding_cap_lamports` bigint NOT NULL DEFAULT 0 FIRST,
  ADD COLUMN `usd_per_usdc` varchar(80) NOT NULL DEFAULT '' FIRST,
  ADD COLUMN `principal_usdc_atoms` bigint NOT NULL DEFAULT 0 FIRST,
  DROP CHECK ck_sol_refund_amount,
  ADD CONSTRAINT ck_sol_refund_terms CHECK (fee_cap_lamports>0 AND principal_usd>0 AND fee_cap_usd>=0 AND sender<>recipient AND
    funding_cap_lamports>=0 AND funding_cap_usd>=0 AND charged_funding_usd BETWEEN 0 AND funding_cap_usd AND (state='refunded' OR charged_funding_usd=0) AND
    ((principal_lamports>0 AND principal_usdc_atoms=0 AND usd_per_usdc='' AND funding_cap_lamports=0 AND funding_cap_usd=0) OR
     (principal_lamports=0 AND principal_usdc_atoms>0 AND usd_per_usdc<>'')));
ALTER TABLE merchant_sol_refund_fee
  ADD COLUMN `funding_cap_usd` decimal(20,2) NOT NULL DEFAULT 0 FIRST,
  ADD COLUMN `previous_funding_usd` decimal(20,2) NOT NULL DEFAULT 0 FIRST,
  ADD COLUMN `funding_cap` bigint NOT NULL DEFAULT 0 FIRST,
  ADD COLUMN `previous_funding` bigint NOT NULL DEFAULT 0 FIRST,
  DROP CHECK ck_sol_fee_increase,
  ADD CONSTRAINT ck_sol_fee_budgets CHECK (
    previous_lamports>0 AND merchant_lamports BETWEEN 0 AND previous_lamports AND cap_lamports>=previous_lamports AND
    previous_usd>=0 AND cap_usd>=previous_usd AND previous_funding>=0 AND funding_cap>=previous_funding AND
    previous_funding_usd>=0 AND funding_cap_usd>=previous_funding_usd AND (cap_lamports>previous_lamports OR funding_cap>previous_funding));
