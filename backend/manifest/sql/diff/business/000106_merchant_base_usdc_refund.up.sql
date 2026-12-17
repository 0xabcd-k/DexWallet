ALTER TABLE merchant_base_refund DROP CHECK ck_base_refund_terms;
ALTER TABLE merchant_base_refund
  ADD COLUMN asset_id varchar(64) NOT NULL DEFAULT 'base-sepolia:eth' AFTER recipient,
  RENAME COLUMN principal_wei TO principal_atoms,
  ADD COLUMN usd_per_usdc varchar(80) NOT NULL DEFAULT '' AFTER principal_atoms;
ALTER TABLE merchant_base_refund ADD CONSTRAINT ck_base_refund_terms CHECK (
  principal_atoms>0 AND principal_usd>0 AND fee_cap_wei>=original_cap_wei AND original_cap_wei>0
  AND merchant_wei BETWEEN 0 AND fee_cap_wei AND fee_cap_usd>=0 AND sender<>recipient
  AND ((asset_id='base-sepolia:eth' AND usd_per_usdc='') OR (asset_id='base-sepolia:usdc' AND usd_per_usdc<>'')));
