ALTER TABLE base_deposit_order DROP CHECK ck_base_deposit_wire,
 ADD CONSTRAINT `ck_base_deposit_wire` CHECK ((`tx_hash` IS NULL AND `sponsor_nonce` IS NULL AND `signed_wire`='' AND `state` IN ('accepted','review'))
   OR (`tx_hash` IS NOT NULL AND `sponsor_nonce` IS NOT NULL AND `signed_wire`<>'' AND `state` IN ('signed','review','credited'))
   OR (`state`='failed' AND `asset_id` IN ('base-sepolia:usdc','base-sepolia:eth') AND (
       (`finalized_height`=0 AND `actual_fee_wei`='0' AND `sponsor_nonce` IS NULL
        AND ((`tx_hash` IS NULL AND `signed_wire`='') OR (`tx_hash` IS NOT NULL AND `signed_wire`<>'')))
       OR (`finalized_height`>0 AND `actual_fee_wei`<>'' AND `sponsor_nonce` IS NOT NULL AND `tx_hash` IS NOT NULL AND `signed_wire`<>''))));
