ALTER TABLE merchant_ton_change ADD COLUMN sent_jetton_atoms BIGINT NULL AFTER recipient_gain_nano,
  ADD COLUMN funding_nano BIGINT NULL AFTER sent_jetton_atoms,
  ADD CONSTRAINT ck_ton_change_jetton CHECK ((sent_jetton_atoms IS NULL AND funding_nano IS NULL) OR
   (sent_jetton_atoms IS NOT NULL AND sent_jetton_atoms>0 AND recipient_gain_nano IS NULL AND
    ((receive_hash IS NULL AND funding_nano IS NULL) OR (receive_hash IS NOT NULL AND funding_nano IS NOT NULL AND funding_nano>=0))));
