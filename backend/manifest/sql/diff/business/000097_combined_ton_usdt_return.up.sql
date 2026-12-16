ALTER TABLE merchant_ton_fee_quote
  DROP CHECK ck_ton_return, DROP CHECK ck_ton_usdt_change,
  ADD CONSTRAINT ck_ton_return CHECK (
    (return_event_id IS NULL AND return_origin_id IS NULL AND return_reason IS NULL) OR
    (return_event_id IS NOT NULL AND return_origin_id IS NOT NULL AND return_reason IS NOT NULL AND return_reason<>'' AND
     ((change_due_nano IS NOT NULL AND change_due_nano>0 AND change_due_usdt IS NULL) OR
      (change_due_usdt IS NOT NULL AND change_due_usdt>0 AND change_due_nano IS NULL)) AND combined_balance_usd=0 AND
     active_slot IS NULL AND failure_hold_id IS NULL AND released_at IS NULL AND (reserved_at IS NULL OR accepted_at IS NOT NULL))),
  ADD CONSTRAINT ck_ton_usdt_change CHECK (change_due_usdt IS NULL OR (change_due_usdt >= 0 AND change_due_nano IS NULL AND (accepted_at IS NOT NULL OR return_event_id IS NOT NULL)));
