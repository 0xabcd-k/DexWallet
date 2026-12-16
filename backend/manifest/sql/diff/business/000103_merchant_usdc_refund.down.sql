ALTER TABLE merchant_sol_refund ADD CONSTRAINT ck_usdc_refund_rollback CHECK (principal_usdc_atoms=0);
ALTER TABLE merchant_sol_refund_fee DROP CHECK ck_sol_fee_budgets;
ALTER TABLE merchant_sol_refund_fee DROP COLUMN previous_funding, DROP COLUMN funding_cap, DROP COLUMN previous_funding_usd, DROP COLUMN funding_cap_usd,
  ADD CONSTRAINT ck_sol_fee_increase CHECK (
    previous_lamports>0 AND merchant_lamports BETWEEN 0 AND previous_lamports AND cap_lamports>previous_lamports AND previous_usd>=0 AND cap_usd>=previous_usd);
ALTER TABLE merchant_sol_refund DROP CHECK ck_sol_refund_terms, DROP CHECK ck_usdc_refund_rollback;
ALTER TABLE merchant_sol_refund DROP COLUMN principal_usdc_atoms, DROP COLUMN usd_per_usdc, DROP COLUMN funding_cap_lamports, DROP COLUMN funding_cap_usd, DROP COLUMN charged_funding_usd,
  ADD CONSTRAINT ck_sol_refund_amount CHECK (principal_lamports>0 AND fee_cap_lamports>0 AND principal_usd>0 AND fee_cap_usd>=0 AND sender<>recipient);
