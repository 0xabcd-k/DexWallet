-- Targeted lookups may be recorded before the block listener has run.
CREATE TABLE base_usdc_return_rollback_guard (history_count BIGINT NOT NULL CHECK (history_count=0));
INSERT INTO base_usdc_return_rollback_guard SELECT COUNT(*) FROM merchant_combined_base_return r
 JOIN chain_transfer_event e ON e.id=r.event_id WHERE e.event_kind='evm_log';
DROP TABLE base_usdc_return_rollback_guard;
ALTER TABLE base_receive_candidate DROP CHECK ck_base_candidate_owner,
 ADD CONSTRAINT ck_base_candidate_owner CHECK ((request_id IS NULL)<>(combined_quote_idx IS NULL) AND (combined_quote_idx IS NULL OR event_kind='evm_value'));
