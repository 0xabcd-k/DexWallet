ALTER TABLE merchant_sol_return_attempt ADD CONSTRAINT sol_return_history_guard CHECK (outcome='pending' AND scan_json IS NULL AND replacement_id IS NULL);
ALTER TABLE merchant_combined_sol_return ADD CONSTRAINT sol_return_consent_guard CHECK (fee_rule='success_only');
ALTER TABLE merchant_combined_sol_return DROP CHECK sol_return_consent_guard, DROP CHECK ck_sol_return_fee_rule, DROP COLUMN fee_rule;
DROP TABLE merchant_sol_return_attempt;
