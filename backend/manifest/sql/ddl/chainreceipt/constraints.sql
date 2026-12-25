ALTER TABLE `chain_transfer_event`
 ADD CONSTRAINT `fk_chain_event_transaction` FOREIGN KEY (`transaction_id`) REFERENCES `chain_observed_transaction` (`id`),
 ADD CONSTRAINT `ck_chain_event_index` CHECK (`instruction_index` >= 0),
 ADD CONSTRAINT `ck_chain_event_decimals` CHECK (`decimals` BETWEEN 0 AND 18);

ALTER TABLE `chain_receive_address`
 ADD CONSTRAINT `ck_receive_route` CHECK (`route`='single_use' OR (`route`='ton_memo' AND `network`='ton-testnet'));

ALTER TABLE `chain_receive_request`
 ADD CONSTRAINT `fk_receive_address` FOREIGN KEY (`address_id`) REFERENCES `chain_receive_address` (`id`),
 ADD CONSTRAINT `fk_receive_event` FOREIGN KEY (`matched_event_id`) REFERENCES `chain_transfer_event` (`id`),
 ADD CONSTRAINT `ck_receive_terms` CHECK (`purpose` IN ('deposit','merchant_payment') AND `beneficiary_id`>0 AND `opens_at`>0 AND `expires_at`>`opens_at`);

ALTER TABLE `ton_receive_cursor`
 ADD CONSTRAINT `fk_ton_receive_address` FOREIGN KEY (`address_id`) REFERENCES `chain_receive_address` (`id`);

ALTER TABLE `ton_receive_candidate`
 ADD CONSTRAINT `fk_ton_receive_cursor` FOREIGN KEY (`cursor_id`) REFERENCES `ton_receive_cursor` (`id`),
 ADD CONSTRAINT `ck_ton_receive_status` CHECK (`status` IN ('pending','matched','unmatched','ignored'));

ALTER TABLE `solana_receive_cursor`
 ADD CONSTRAINT `ck_sol_receive_cursor` CHECK (`id`=1 AND `last_slot`>0);

ALTER TABLE `solana_receive_candidate`
 ADD CONSTRAINT `fk_sol_receive_request` FOREIGN KEY (`request_id`) REFERENCES `chain_receive_request` (`id`),
 ADD CONSTRAINT ck_sol_receive_target CHECK ((request_id IS NULL)=(combined_collector IS NOT NULL)),
 ADD CONSTRAINT `ck_sol_receive_status` CHECK (`status` IN (_ascii'pending',_ascii'matched',_ascii'unmatched',_ascii'ignored'));

ALTER TABLE `base_receive_cursor`
 ADD CONSTRAINT `ck_base_receive_cursor` CHECK (`height`>0 AND `asset_id` IN ('base-sepolia:eth','base-sepolia:usdc'));

ALTER TABLE `base_receive_candidate`
 ADD CONSTRAINT `fk_base_receive_request` FOREIGN KEY (`request_id`) REFERENCES `chain_receive_request` (`id`),
 ADD CONSTRAINT `ck_base_receive_status` CHECK (`status` IN (_ascii'pending',_ascii'matched',_ascii'unmatched')),
 ADD CONSTRAINT `ck_base_receive_position` CHECK ((`event_kind`=_ascii'evm_value' AND `event_index`=0) OR (`event_kind`=_ascii'evm_log' AND `event_index`>=0) OR (`event_kind`=_ascii'evm_call' AND `event_index`>0));

ALTER TABLE `chain_receive_request` ADD KEY `idx_receive_asset_open` (`asset_id`,`opens_at`);

ALTER TABLE `tron_receive_cursor`
 ADD CONSTRAINT `ck_tron_receive_height` CHECK (`height`>0);

ALTER TABLE base_receive_candidate
 ADD CONSTRAINT fk_base_candidate_quote FOREIGN KEY (combined_quote_idx) REFERENCES merchant_combined_base_quote(quote_idx),
 ADD CONSTRAINT ck_base_candidate_owner CHECK ((request_id IS NULL)<>(combined_quote_idx IS NULL) AND (combined_quote_idx IS NULL OR event_kind IN ('evm_value','evm_log')));

ALTER TABLE `chain_receipt_surplus`
 ADD CONSTRAINT fk_receipt_surplus_event FOREIGN KEY (event_id) REFERENCES chain_transfer_event (id),
 ADD CONSTRAINT fk_receipt_surplus_split FOREIGN KEY (split_event_id) REFERENCES chain_receive_request (matched_event_id),
 ADD CONSTRAINT fk_receipt_surplus_request FOREIGN KEY (refund_request_id) REFERENCES chain_receive_request (id),
 ADD CONSTRAINT ck_receipt_surplus_source CHECK (
   (return_kind='' AND split_event_id IS NOT NULL AND split_event_id=event_id AND refund_request_id IS NULL)
   OR (return_kind IN ('duplicate','late','underpaid') AND split_event_id IS NULL AND refund_request_id IS NOT NULL)),
 ADD CONSTRAINT `ck_receipt_surplus_positive` CHECK (`excess_atoms` REGEXP _ascii'^[1-9][0-9]{0,77}$');

ALTER TABLE chain_sol_surplus_return
 ADD CONSTRAINT fk_sol_surplus_event FOREIGN KEY (event_id) REFERENCES chain_receipt_surplus (event_id),
 ADD CONSTRAINT fk_sol_surplus_current FOREIGN KEY (payout_id) REFERENCES solana_payout (id),
 ADD CONSTRAINT ck_sol_surplus_case CHECK (
    responsibility IN ('payer','platform') AND charged_atoms>=0 AND (asset_id IN ('solana-devnet:sol','solana-devnet:usdc') OR asset_id REGEXP '^solana-devnet:usdt:[1-9A-HJ-NP-Za-km-z]{32,44}$')
    AND state IN ('ready','paying','fee_review','returned','residual')
    AND (state='ready' OR payout_id IS NOT NULL)
    AND pending_atoms REGEXP '^(0|[1-9][0-9]{0,19})$'
    AND (state='returned')=(pending_atoms='0'));

ALTER TABLE chain_sol_surplus_attempt
 ADD CONSTRAINT fk_sol_surplus_case FOREIGN KEY (event_id) REFERENCES chain_sol_surplus_return (event_id),
 ADD CONSTRAINT fk_sol_surplus_payout FOREIGN KEY (payout_id) REFERENCES solana_payout (id),
 ADD CONSTRAINT ck_sol_surplus_attempt CHECK (
    previous_id>=0 AND previous_id<>payout_id AND prior_charge>=0 AND quoted_fee>0 AND fee_cap>=prior_charge
    AND valid_until>0 AND wallet_signature<>'' AND gross_atoms REGEXP '^[1-9][0-9]{0,19}$'
    AND (network_fee IS NULL OR network_fee>=0) AND fee_bearer IN ('','platform','payer'));

ALTER TABLE chain_sol_surplus_consent
 ADD CONSTRAINT fk_sol_consent_case FOREIGN KEY (event_id) REFERENCES chain_sol_surplus_return (event_id),
 ADD CONSTRAINT fk_sol_consent_user FOREIGN KEY (user_id) REFERENCES `user` (id),
 ADD CONSTRAINT ck_sol_surplus_consent CHECK (
    previous_id>=0 AND quoted_fee>0 AND valid_until>0 AND sponsor<>'' AND CHAR_LENGTH(quote_idx)=32
    AND (wallet_signature='')=(accepted_at IS NULL));

ALTER TABLE chain_sol_surplus_attempt
 ADD CONSTRAINT ck_surplus_attempt_pricing CHECK (quoted_funding>=0 AND ((sol_usd='' AND token_usd='' AND quoted_funding=0) OR (sol_usd<>'' AND token_usd<>'')));

ALTER TABLE chain_sol_surplus_consent
 ADD CONSTRAINT ck_surplus_consent_pricing CHECK (quoted_funding>=0 AND ((sol_usd='' AND token_usd='' AND quoted_funding=0) OR (sol_usd<>'' AND token_usd<>'')));

ALTER TABLE chain_base_surplus_return
 ADD CONSTRAINT fk_base_surplus_event FOREIGN KEY (event_id) REFERENCES chain_receipt_surplus (event_id),
 ADD CONSTRAINT fk_base_surplus_current FOREIGN KEY (payout_id) REFERENCES base_payout (id),
 ADD CONSTRAINT ck_base_surplus_return CHECK (
    asset_id IN ('base-sepolia:eth','base-sepolia:usdc') AND
    responsibility IN ('payer','platform') AND state IN ('ready','paying','fee_review','returned','residual')
    AND (state='ready' OR payout_id IS NOT NULL)
    AND pending_atoms REGEXP '^(0|[1-9][0-9]{0,77})$' AND charged_atoms REGEXP '^(0|[1-9][0-9]{0,77})$'
    AND (state='returned')=(pending_atoms='0'));

ALTER TABLE chain_base_surplus_attempt
 ADD CONSTRAINT fk_base_surplus_case FOREIGN KEY (event_id) REFERENCES chain_base_surplus_return (event_id),
 ADD CONSTRAINT fk_base_surplus_payout FOREIGN KEY (payout_id) REFERENCES base_payout (id),
 ADD CONSTRAINT fk_base_surplus_user FOREIGN KEY (user_id) REFERENCES `user` (id),
 ADD CONSTRAINT ck_base_surplus_attempt CHECK (
    (eth_usd='')=(usdc_usd='') AND
    previous_id>=0 AND valid_until>0 AND CHAR_LENGTH(quote_idx)=32 AND CHAR_LENGTH(sponsor)=42
    AND gross_atoms REGEXP '^[1-9][0-9]{0,77}$' AND prior_atoms REGEXP '^(0|[1-9][0-9]{0,77})$'
    AND budget_wei REGEXP '^[1-9][0-9]{0,77}$' AND (actual_wei IS NULL OR actual_wei REGEXP '^(0|[1-9][0-9]{0,77})$')
    AND (payout_id IS NULL OR CHAR_LENGTH(wallet_signature)=132)
    AND (actual_wei IS NULL OR payout_id IS NOT NULL) AND fee_bearer IN ('','payer','platform')
    AND (actual_wei IS NOT NULL OR (failure_json IS NULL AND fee_bearer='')));

ALTER TABLE chain_ton_surplus_return
 ADD CONSTRAINT fk_ton_surplus_event FOREIGN KEY (event_id) REFERENCES chain_receipt_surplus (event_id),
 ADD CONSTRAINT fk_ton_surplus_current FOREIGN KEY (intent_id) REFERENCES chain_send_intent (id),
 ADD CONSTRAINT ck_ton_surplus_return CHECK (
    asset_id IN ('ton-testnet:ton','ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e') AND
    responsibility IN ('payer','platform') AND state IN ('ready','paying','fee_review','returned','residual')
    AND (state='ready' OR intent_id IS NOT NULL)
    AND pending_atoms>=0 AND charged_atoms>=0 AND (state='returned')=(pending_atoms=0));

ALTER TABLE chain_ton_surplus_attempt
 ADD CONSTRAINT fk_ton_surplus_case FOREIGN KEY (event_id) REFERENCES chain_ton_surplus_return (event_id),
 ADD CONSTRAINT fk_ton_surplus_intent FOREIGN KEY (intent_id) REFERENCES chain_send_intent (id),
 ADD CONSTRAINT fk_ton_surplus_user FOREIGN KEY (user_id) REFERENCES `user` (id),
 ADD CONSTRAINT ck_ton_surplus_attempt CHECK (
    (ton_usd='')=(usdt_usd='') AND estimated_fee_nano>=0 AND estimated_funding_nano>=0
    AND estimated_fee_nano+estimated_funding_nano<=budget_nano AND funding_nano>=0
    AND (ton_usd<>'' OR (estimated_fee_nano=0 AND estimated_funding_nano=0 AND funding_nano=0 AND jetton_evidence IS NULL))
    AND (actual_nano IS NOT NULL OR (funding_nano=0 AND jetton_evidence IS NULL)) AND
    previous_id>=0 AND valid_until>0 AND CHAR_LENGTH(quote_idx)=32 AND CHAR_LENGTH(sponsor)=66 AND CHAR_LENGTH(public_key)=64
    AND gross_atoms>0 AND prior_atoms>=0 AND budget_nano>0 AND estimated_gain_atoms>0 AND estimated_gain_atoms<=gross_atoms
    AND (intent_id IS NULL OR CHAR_LENGTH(wallet_signature)=128)
    AND (actual_nano IS NULL OR (intent_id IS NOT NULL AND actual_nano>=0))
    AND storage_nano>=0 AND gain_atoms>=0 AND fee_bearer IN ('','payer','platform')
    AND (actual_nano IS NOT NULL OR (failure_json IS NULL AND fee_bearer='' AND gain_atoms=0))
    AND (failure_json IS NULL OR gain_atoms=0));

ALTER TABLE chain_receipt_supplement
 ADD CONSTRAINT fk_sol_supplement_request FOREIGN KEY (request_id) REFERENCES chain_receive_request (id),
 ADD CONSTRAINT fk_sol_supplement_first FOREIGN KEY (first_event_id) REFERENCES chain_transfer_event (id),
 ADD CONSTRAINT fk_sol_supplement_second FOREIGN KEY (second_event_id) REFERENCES chain_transfer_event (id),
 ADD CONSTRAINT fk_sol_supplement_user FOREIGN KEY (user_id) REFERENCES `user` (id),
 ADD CONSTRAINT ck_sol_supplement_terms CHECK (first_event_id<>second_event_id AND first_revision>=0 AND second_revision>=0 AND CHAR_LENGTH(proposal_idx)=32),
 ADD CONSTRAINT ck_sol_supplement_confirmation CHECK (
    (confirmed_at IS NULL AND user_id IS NULL AND wallet_signature=_ascii'' AND signed_until=0) OR
    (confirmed_at IS NOT NULL AND user_id IS NOT NULL AND wallet_signature<>_ascii'' AND signed_until>0)),
 ADD CONSTRAINT ck_receipt_supplement_scope CHECK (
    (network IN ('solana-devnet','base-sepolia') AND CHAR_LENGTH(wallet_public_key)=0) OR
    (network='ton-testnet' AND ((confirmed_at IS NULL AND CHAR_LENGTH(wallet_public_key)=0) OR
    (confirmed_at IS NOT NULL AND CHAR_LENGTH(wallet_public_key)=64 AND CHAR_LENGTH(wallet_signature)=128))));
