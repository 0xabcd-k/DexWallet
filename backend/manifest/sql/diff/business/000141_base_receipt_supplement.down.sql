-- Pending Base proposals also need their network, even without a signature.
ALTER TABLE chain_receipt_supplement
 ADD CONSTRAINT ck_no_base_supplement CHECK (network='solana-devnet' AND CHAR_LENGTH(wallet_signature)<=88);
ALTER TABLE chain_receipt_supplement
 DROP CHECK ck_no_base_supplement,
 DROP CHECK ck_receipt_supplement_network,
 DROP COLUMN network,
 MODIFY wallet_signature VARCHAR(88) NOT NULL DEFAULT '',
 RENAME TO chain_sol_supplement;
