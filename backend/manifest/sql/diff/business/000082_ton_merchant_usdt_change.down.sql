ALTER TABLE merchant_ton_fee_quote ADD CONSTRAINT ck_usdt_merchant_rollback CHECK (accepted_at IS NULL OR COALESCE(JSON_UNQUOTE(JSON_EXTRACT(snapshot_json,'$.AssetID')),'') <> 'ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e');
ALTER TABLE merchant_ton_fee_quote DROP CHECK ck_usdt_merchant_rollback, DROP CHECK ck_ton_usdt_change, DROP COLUMN change_due_usdt;
