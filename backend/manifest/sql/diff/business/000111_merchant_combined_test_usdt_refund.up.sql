-- ck_sol_refund_asset already restricts each principal to SOL, USDC or a test USDT mint.
ALTER TABLE merchant_sol_refund
  DROP CHECK ck_sol_refund_combined_asset,
  ADD CONSTRAINT ck_sol_refund_combined_balance CHECK (
    (combined_attempt_id IS NULL AND balance_usd=0) OR
    (combined_attempt_id IS NOT NULL AND balance_usd>0));
