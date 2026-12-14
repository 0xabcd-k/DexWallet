ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT `ck_hold_source` CHECK (`business_id` > 0 AND `business_type` IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee', 'base_gas_fee', 'base_deposit_gas_fee', 'ton_deposit_gas_fee', 'ton_merchant_failure', 'ton_merchant_change', 'combined_sol_principal', 'combined_sol_failure', 'combined_sol_return', 'combined_return_ata'));

ALTER TABLE merchant_combined_sol_return
 ADD COLUMN funding_cap_lamports BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN funding_cap_usd DECIMAL(20,2) NOT NULL DEFAULT 0,
 ADD COLUMN funding_hold_id BIGINT NULL,
 ADD COLUMN charged_funding_usd DECIMAL(20,2) NOT NULL DEFAULT 0,
 ADD UNIQUE KEY uk_combined_return_funding (funding_hold_id),
 ADD CONSTRAINT fk_return_funding_hold FOREIGN KEY(funding_hold_id) REFERENCES account_hold(id),
 ADD CONSTRAINT ck_return_funding CHECK (
   funding_cap_lamports>=0 AND funding_cap_usd>=0 AND charged_funding_usd BETWEEN 0 AND funding_cap_usd AND
   (funding_cap_lamports=0 OR (responsibility='payer' AND fee_quote_idx IS NOT NULL)) AND
   (funding_cap_usd=0 OR funding_cap_lamports>0) AND
   ((payout_id IS NOT NULL AND funding_cap_usd>0)=(funding_hold_id IS NOT NULL)) AND
   (charged_funding_usd=0 OR returned_at IS NOT NULL));

INSERT INTO merchant_combined_sol_collector(owner,first_reserved_at)
 SELECT JSON_UNQUOTE(JSON_EXTRACT(snapshot_json,'$.Recipient')),MIN(reserved_at) FROM merchant_combined_sol_quote
 WHERE reserved_at IS NOT NULL AND JSON_UNQUOTE(JSON_EXTRACT(snapshot_json,'$.AssetID'))='solana-devnet:usdc'
 GROUP BY JSON_UNQUOTE(JSON_EXTRACT(snapshot_json,'$.Recipient'))
 ON DUPLICATE KEY UPDATE first_reserved_at=LEAST(first_reserved_at,VALUES(first_reserved_at));
