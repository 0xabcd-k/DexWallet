ALTER TABLE chain_receipt_supplement
 DROP CHECK ck_receipt_supplement_network,
 ADD COLUMN wallet_public_key VARCHAR(64) NOT NULL DEFAULT '',
 ADD CONSTRAINT ck_receipt_supplement_scope CHECK (
    (network IN ('solana-devnet','base-sepolia') AND CHAR_LENGTH(wallet_public_key)=0) OR
    (network='ton-testnet' AND ((confirmed_at IS NULL AND CHAR_LENGTH(wallet_public_key)=0) OR
    (confirmed_at IS NOT NULL AND CHAR_LENGTH(wallet_public_key)=64 AND CHAR_LENGTH(wallet_signature)=128))));
