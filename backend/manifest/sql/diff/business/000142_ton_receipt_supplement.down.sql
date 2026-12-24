-- Refuse rollback even for an unsigned TON pair.
ALTER TABLE chain_receipt_supplement
 ADD CONSTRAINT ck_no_ton_supplement CHECK (network<>'ton-testnet');
ALTER TABLE chain_receipt_supplement
 DROP CHECK ck_no_ton_supplement,
 DROP CHECK ck_receipt_supplement_scope,
 DROP COLUMN wallet_public_key,
 ADD CONSTRAINT ck_receipt_supplement_network CHECK (network IN ('solana-devnet','base-sepolia'));
