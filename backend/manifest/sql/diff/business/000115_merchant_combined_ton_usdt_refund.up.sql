ALTER TABLE merchant_ton_refund
  DROP CHECK ck_ton_refund_combined,
  ADD CONSTRAINT ck_ton_refund_combined_balance CHECK (
    (combined_ton_id IS NULL AND balance_usd=0) OR
    (combined_ton_id IS NOT NULL AND balance_usd>0));
