ALTER TABLE merchant_order ADD ton_quote_idx CHAR(32) NULL, ADD UNIQUE KEY uk_order_ton_quote(ton_quote_idx);
ALTER TABLE merchant_ton_fee_quote ADD accepted_at DATETIME(3) NULL, ADD change_due_nano BIGINT NULL, ADD KEY ix_ton_payment_day(payer_id,accepted_at), DROP CHECK ck_ton_fee_lifecycle,
ADD CONSTRAINT ck_ton_fee_lifecycle CHECK (
    (accepted_at IS NULL AND reserved_at IS NULL AND released_at IS NULL AND active_slot IS NULL AND failure_hold_id IS NULL AND change_hold_id IS NULL)
    OR (reserved_at IS NOT NULL AND reserved_at < expires_at AND (
      (accepted_at IS NULL AND released_at IS NULL AND active_slot IS NOT NULL AND active_slot=1)
      OR (accepted_at IS NOT NULL AND accepted_at >= reserved_at AND accepted_at < expires_at AND active_slot IS NULL AND released_at IS NULL)
      OR (accepted_at IS NULL AND released_at IS NOT NULL AND released_at>=reserved_at AND active_slot IS NULL))));

CREATE TABLE `merchant_ton_change` (
  `quote_idx` CHAR(32) NOT NULL,
  `seqno` BIGINT NOT NULL,
  `valid_until` BIGINT NOT NULL,
  `sent_nano` BIGINT NOT NULL,
  `platform_signature` CHAR(128) NOT NULL,
  `body_hash` CHAR(64) NOT NULL,
  `broadcast_at` DATETIME(3) NULL,
  `receive_hash` CHAR(64) NULL,
  `recipient_gain_nano` BIGINT NULL,
  `fee_nano` BIGINT NULL,
  `charged_usd` DECIMAL(36,2) NULL,
  PRIMARY KEY (quote_idx),
  UNIQUE KEY uk_ton_change_body (body_hash),
  UNIQUE KEY uk_ton_change_receive (receive_hash)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;
ALTER TABLE merchant_ton_change ADD CONSTRAINT fk_ton_change_quote FOREIGN KEY (quote_idx) REFERENCES merchant_ton_fee_quote(quote_idx);
