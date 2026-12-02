ALTER TABLE deposit_quote_confirmation ADD CONSTRAINT base_grant_rollback_guard CHECK (JSON_EXTRACT(snapshot_json,'$.BasePaymentCapUSD') IS NULL);
ALTER TABLE deposit_quote_confirmation DROP CHECK base_grant_rollback_guard;
ALTER TABLE base_payout DROP CHECK ck_base_change_budget, DROP COLUMN merchant_budget_wei, DROP COLUMN merchant_cost_decision, DROP COLUMN merchant_cost_reason;
DROP TABLE merchant_base_gas_grant;
ALTER TABLE account_hold DROP CHECK ck_hold_source, ADD CONSTRAINT ck_hold_source CHECK (business_id > 0 AND business_type IN ('withdrawal', 'payment', 'withdrawal_fee', 'sol_gas_fee'));
