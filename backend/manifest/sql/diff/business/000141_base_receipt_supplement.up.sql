-- All existing rows were proposed for Solana Devnet.
ALTER TABLE chain_sol_supplement
 RENAME TO chain_receipt_supplement,
 MODIFY wallet_signature VARCHAR(132) NOT NULL DEFAULT '',
 ADD COLUMN network VARCHAR(32) NOT NULL DEFAULT 'solana-devnet',
 ADD CONSTRAINT ck_receipt_supplement_network CHECK (network IN ('solana-devnet','base-sepolia'));
