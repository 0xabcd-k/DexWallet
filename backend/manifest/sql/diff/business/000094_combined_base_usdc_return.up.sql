ALTER TABLE base_receive_candidate DROP CHECK ck_base_candidate_owner,
 ADD CONSTRAINT ck_base_candidate_owner CHECK ((request_id IS NULL)<>(combined_quote_idx IS NULL) AND (combined_quote_idx IS NULL OR event_kind IN ('evm_value','evm_log')));
