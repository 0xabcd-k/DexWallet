ALTER TABLE merchant_sol_refund
  DROP CHECK ck_sol_refund_combined_balance,
  ADD CONSTRAINT ck_sol_refund_combined_asset CHECK (
    (combined_attempt_id IS NULL AND balance_usd=0) OR
    (combined_attempt_id IS NOT NULL AND balance_usd>0 AND asset_id IN ('solana-devnet:sol','solana-devnet:usdc')));
