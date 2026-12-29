ALTER TABLE `merchant_enterprise`
  ADD CONSTRAINT `fk_enterprise_main_account` FOREIGN KEY (`main_account_id`) REFERENCES `merchant_user` (`id`);
ALTER TABLE `merchant_profile`
  ADD CONSTRAINT `fk_merchant_enterprise` FOREIGN KEY (`enterprise_id`) REFERENCES `merchant_enterprise` (`id`),
  ADD CONSTRAINT `ck_merchant_state` CHECK (`state` IN ('draft','pending','returned','active','paused') AND `revision`>0);
ALTER TABLE `merchant_application`
  ADD CONSTRAINT `fk_merchant_application` FOREIGN KEY (`merchant_id`) REFERENCES `merchant_profile` (`id`);

ALTER TABLE `merchant_settlement_address`
  ADD CONSTRAINT `fk_settlement_address_merchant` FOREIGN KEY (`merchant_id`) REFERENCES `merchant_profile` (`id`),
  ADD CONSTRAINT `ck_settlement_address_state` CHECK (`version`>0 AND `state` IN ('pending','approved','returned'));

ALTER TABLE `merchant_api_credential`
  ADD CONSTRAINT `fk_api_credential_merchant` FOREIGN KEY (`merchant_id`) REFERENCES `merchant_profile` (`id`),
  ADD CONSTRAINT `ck_api_credential_version` CHECK (`version`>0);

ALTER TABLE `merchant_checkout_return`
  ADD CONSTRAINT `fk_checkout_return_merchant` FOREIGN KEY (`merchant_id`) REFERENCES `merchant_profile` (`id`);

ALTER TABLE `merchant_order`
  ADD CONSTRAINT `fk_order_merchant` FOREIGN KEY (`merchant_id`) REFERENCES `merchant_profile` (`id`),
  ADD CONSTRAINT `ck_order_amount` CHECK (`amount_usd`>0 AND `valid_minutes` BETWEEN 1 AND 1440 AND `expires_at`>`created_at`),
  ADD CONSTRAINT `ck_merchant_order_state` CHECK (`state` IN ('open','closed','paid','processing'));

ALTER TABLE `merchant_balance_payment`
  ADD CONSTRAINT `fk_merchant_payment_order` FOREIGN KEY (`id`) REFERENCES `merchant_order` (`id`),
  ADD CONSTRAINT `fk_merchant_payment_payer` FOREIGN KEY (`payer_id`) REFERENCES `user` (`id`),
  ADD CONSTRAINT `fk_merchant_payment_voucher` FOREIGN KEY (`voucher_id`) REFERENCES `ledger_voucher` (`id`),
  ADD CONSTRAINT `fk_merchant_payment_limit` FOREIGN KEY (`limit_plan_id`) REFERENCES `transfer_limit_plan` (`id`),
  ADD CONSTRAINT `ck_merchant_payment_amount` CHECK (`amount_usd`>0);
ALTER TABLE `merchant_payable`
  ADD CONSTRAINT `fk_merchant_payable_profile` FOREIGN KEY (`merchant_id`) REFERENCES `merchant_profile` (`id`),
  ADD CONSTRAINT `ck_merchant_payable_balance` CHECK (`balance_usd`>=0);

ALTER TABLE `merchant_base_payment`
  ADD CONSTRAINT `fk_merchant_base_order` FOREIGN KEY (`order_id`) REFERENCES `merchant_order` (`id`),
  ADD CONSTRAINT `fk_merchant_base_payer` FOREIGN KEY (`payer_id`) REFERENCES `user` (`id`),
  ADD CONSTRAINT `fk_merchant_base_quote` FOREIGN KEY (`quote_idx`) REFERENCES `deposit_quote_confirmation` (`quote_idx`),
  ADD CONSTRAINT `ck_merchant_base_change` CHECK (`refund_attempt`>=0 AND
      ((`settled_at` IS NULL AND `charged_atoms`='' AND `refund_atoms`='') OR
       (`settled_at` IS NOT NULL AND `charged_atoms`<>'' AND `refund_atoms`<>'')));

ALTER TABLE merchant_base_gas_grant
 ADD CONSTRAINT fk_base_grant_order FOREIGN KEY (quote_idx) REFERENCES merchant_base_payment(quote_idx),
 ADD CONSTRAINT fk_base_grant_hold FOREIGN KEY (hold_id) REFERENCES account_hold(id),
 ADD CONSTRAINT ck_base_grant CHECK (purpose IN ('payment','change') AND cap_usd>=0 AND REGEXP_LIKE(used_wei,'^(0|[1-9][0-9]{0,77})$') AND
 ((outcome='' AND charged_usd IS NULL) OR (outcome IN ('covered_on_chain','not_executed','ordinary_failure','platform_fault','returned','budget_used') AND charged_usd BETWEEN 0 AND cap_usd AND charged_usd IS NOT NULL)));

ALTER TABLE merchant_order ADD CONSTRAINT fk_order_combined_ton FOREIGN KEY (combined_ton_id) REFERENCES merchant_ton_fee_quote(id);
ALTER TABLE merchant_ton_fee_quote
  ADD CONSTRAINT fk_ton_return_event FOREIGN KEY (return_event_id) REFERENCES chain_transfer_event(id),
  ADD CONSTRAINT fk_ton_return_origin FOREIGN KEY (return_origin_id) REFERENCES merchant_ton_fee_quote(id),
  ADD CONSTRAINT ck_ton_return CHECK (
    (return_event_id IS NULL AND return_origin_id IS NULL AND return_reason IS NULL) OR
    (return_event_id IS NOT NULL AND return_origin_id IS NOT NULL AND return_reason IS NOT NULL AND return_reason<>'' AND
     ((change_due_nano IS NOT NULL AND change_due_nano>0 AND change_due_usdt IS NULL) OR
      (change_due_usdt IS NOT NULL AND change_due_usdt>0 AND change_due_nano IS NULL)) AND combined_balance_usd=0 AND
     active_slot IS NULL AND failure_hold_id IS NULL AND released_at IS NULL AND (reserved_at IS NULL OR accepted_at IS NOT NULL))),
  ADD CONSTRAINT fk_ton_principal_hold FOREIGN KEY (principal_hold_id) REFERENCES account_hold(id),
  ADD CONSTRAINT ck_ton_combined CHECK (
    (combined_balance_usd=0 AND principal_hold_id IS NULL) OR
    (combined_balance_usd>0 AND ((reserved_at IS NULL AND principal_hold_id IS NULL) OR (reserved_at IS NOT NULL AND principal_hold_id IS NOT NULL)))),
  ADD CONSTRAINT ck_ton_usdt_change CHECK (change_due_usdt IS NULL OR (change_due_usdt >= 0 AND change_due_nano IS NULL AND (accepted_at IS NOT NULL OR return_event_id IS NOT NULL))),
  ADD CONSTRAINT fk_ton_fee_order FOREIGN KEY (order_id) REFERENCES merchant_order(id),
  ADD CONSTRAINT fk_ton_fee_failure_hold FOREIGN KEY (failure_hold_id) REFERENCES account_hold(id),
  ADD CONSTRAINT fk_ton_fee_change_hold FOREIGN KEY (change_hold_id) REFERENCES account_hold(id),
  ADD CONSTRAINT ck_ton_fee_lifecycle CHECK (
    (accepted_at IS NULL AND reserved_at IS NULL AND released_at IS NULL AND active_slot IS NULL AND failure_hold_id IS NULL AND change_hold_id IS NULL)
    OR (reserved_at IS NOT NULL AND reserved_at < expires_at AND (
      (accepted_at IS NULL AND released_at IS NULL AND active_slot IS NOT NULL AND active_slot=1)
      OR (accepted_at IS NOT NULL AND accepted_at >= reserved_at AND accepted_at < expires_at AND active_slot IS NULL AND released_at IS NULL)
      OR (accepted_at IS NULL AND released_at IS NOT NULL AND released_at>=reserved_at AND active_slot IS NULL))));

ALTER TABLE merchant_ton_change ADD CONSTRAINT fk_ton_change_quote FOREIGN KEY (quote_idx) REFERENCES merchant_ton_fee_quote(quote_idx);

ALTER TABLE merchant_ton_change ADD CONSTRAINT ck_ton_change_jetton CHECK ((sent_jetton_atoms IS NULL AND funding_nano IS NULL) OR
   (sent_jetton_atoms IS NOT NULL AND sent_jetton_atoms>0 AND recipient_gain_nano IS NULL AND
    ((receive_hash IS NULL AND funding_nano IS NULL) OR (receive_hash IS NOT NULL AND funding_nano IS NOT NULL AND funding_nano>=0))));
ALTER TABLE merchant_ton_change ADD CONSTRAINT ck_ton_change_retry CHECK
  (used_failure_nano>=0 AND failure_state IN ('','awaiting_review','retry_ready','budget_exhausted') AND
   (failure_state='' OR receive_hash IS NULL) AND (failure_state<>'budget_exhausted' OR charged_usd IS NOT NULL));
ALTER TABLE merchant_ton_change_failure
  ADD CONSTRAINT fk_ton_change_failure FOREIGN KEY (quote_idx) REFERENCES merchant_ton_change(quote_idx),
  ADD CONSTRAINT ck_ton_change_failure_cost CHECK (fee_nano>=storage_nano AND storage_nano>=0 AND platform_shortfall IN (0,1)),
  ADD CONSTRAINT ck_ton_change_decision CHECK (
    (decision='' AND reviewed_at IS NULL AND reason='') OR
    (decision IN ('ordinary_failure','platform_fault') AND reviewed_at IS NOT NULL AND reason<>'' AND
     (platform_shortfall=0 OR decision='platform_fault')));

ALTER TABLE merchant_combined_sol_quote
  ADD CONSTRAINT fk_combined_sol_order FOREIGN KEY (order_id) REFERENCES merchant_order(id),
  ADD CONSTRAINT fk_combined_sol_principal FOREIGN KEY (principal_hold_id) REFERENCES account_hold(id),
  ADD CONSTRAINT fk_combined_sol_fee FOREIGN KEY (failure_hold_id) REFERENCES account_hold(id),
  ADD CONSTRAINT ck_combined_sol_funds CHECK (balance_usd>0 AND failure_cap_usd>=0),
  ADD CONSTRAINT ck_combined_sol_lifecycle CHECK (
    (state='offered' AND reserved_at IS NULL AND released_at IS NULL AND principal_hold_id IS NULL AND failure_hold_id IS NULL)
    OR (reserved_at IS NOT NULL AND reserved_at<expires_at AND principal_hold_id IS NOT NULL
      AND ((failure_cap_usd=0 AND failure_hold_id IS NULL) OR (failure_cap_usd>0 AND failure_hold_id IS NOT NULL))
      AND ((state IN ('reserved_unsigned','accepted','settled','failed') AND released_at IS NULL) OR (state='released' AND released_at IS NOT NULL AND released_at>=reserved_at))));
ALTER TABLE merchant_order ADD CONSTRAINT fk_order_combined_sol FOREIGN KEY (combined_attempt_id) REFERENCES merchant_combined_sol_quote(id);

ALTER TABLE merchant_combined_sol_return
 ADD CONSTRAINT fk_return_funding_hold FOREIGN KEY(funding_hold_id) REFERENCES account_hold(id),
 ADD CONSTRAINT ck_return_funding CHECK (
   funding_cap_lamports>=0 AND funding_cap_usd>=0 AND charged_funding_usd BETWEEN 0 AND funding_cap_usd AND
   (funding_cap_lamports=0 OR (responsibility='payer' AND fee_quote_idx IS NOT NULL)) AND
   (funding_cap_usd=0 OR funding_cap_lamports>0) AND
   ((payout_id IS NOT NULL AND funding_cap_usd>0)=(funding_hold_id IS NOT NULL)) AND
   (charged_funding_usd=0 OR returned_at IS NOT NULL)),
 ADD CONSTRAINT ck_sol_return_fee_rule CHECK (fee_rule='success_only' OR (fee_rule='cumulative_v1' AND responsibility='payer' AND authorized_at IS NOT NULL)),
 ADD CONSTRAINT fk_combined_return_event FOREIGN KEY(event_id) REFERENCES chain_transfer_event(id),
 ADD CONSTRAINT fk_combined_return_attempt FOREIGN KEY(attempt_id) REFERENCES merchant_combined_sol_quote(id),
 ADD CONSTRAINT fk_combined_return_hold FOREIGN KEY(fee_hold_id) REFERENCES account_hold(id),
 ADD CONSTRAINT fk_combined_return_payout FOREIGN KEY(payout_id) REFERENCES solana_payout(id),
 ADD CONSTRAINT ck_combined_return_review CHECK (
   eligibility IN ('verified','source_review','timing_review','transfer_review','ownership_review') AND
   ((responsibility='' AND reviewed_at IS NULL AND reviewed_by='' AND review_reason='') OR
    (eligibility='verified' AND responsibility IN ('payer','platform') AND reviewed_at IS NOT NULL AND reviewed_by<>'' AND review_reason<>''))),
 ADD CONSTRAINT ck_combined_return_quote CHECK (
   (fee_quote_idx IS NULL AND usd_per_sol IS NULL AND fee_cap_lamports IS NULL AND fee_cap_usd IS NULL AND quote_expires_at IS NULL AND authorized_at IS NULL) OR
   (responsibility='payer' AND fee_quote_idx IS NOT NULL AND usd_per_sol IS NOT NULL AND usd_per_sol>0 AND fee_cap_lamports IS NOT NULL AND fee_cap_lamports>0 AND fee_cap_usd IS NOT NULL AND fee_cap_usd>=0 AND quote_expires_at IS NOT NULL AND (authorized_at IS NULL OR authorized_at<quote_expires_at))),
 ADD CONSTRAINT ck_combined_return_payout CHECK (
   (payout_id IS NULL AND fee_hold_id IS NULL) OR
   (payout_id IS NOT NULL AND ((responsibility='platform' AND fee_hold_id IS NULL) OR
    (responsibility='payer' AND authorized_at IS NOT NULL AND ((fee_cap_usd=0 AND fee_hold_id IS NULL) OR (fee_cap_usd>0 AND fee_hold_id IS NOT NULL)))))),
 ADD CONSTRAINT ck_combined_return_settled CHECK (
   (returned_at IS NULL AND paid_fee_lamports IS NULL AND charged_usd IS NULL) OR
   (returned_at IS NOT NULL AND payout_id IS NOT NULL AND paid_fee_lamports IS NOT NULL AND paid_fee_lamports>0 AND charged_usd IS NOT NULL AND charged_usd>=0 AND
    ((responsibility='platform' AND charged_usd=0) OR (responsibility='payer' AND charged_usd<=fee_cap_usd))));

ALTER TABLE merchant_sol_return_attempt
 ADD CONSTRAINT fk_sol_return_attempt_payout FOREIGN KEY(payout_id) REFERENCES solana_payout(id),
 ADD CONSTRAINT fk_sol_return_attempt_case FOREIGN KEY(return_id) REFERENCES merchant_combined_sol_return(id),
 ADD CONSTRAINT fk_sol_return_replacement FOREIGN KEY(replacement_id) REFERENCES solana_payout(id),
 ADD CONSTRAINT ck_sol_return_attempt_proof CHECK (blockhash_slot>=0 AND
    ((outcome='pending' AND failure_json IS NULL AND network_fee=0) OR
     (outcome='absent' AND scan_json IS NOT NULL AND failure_json IS NULL AND network_fee=0) OR
     (outcome='failed' AND failure_json IS NOT NULL AND network_fee>0))),
 ADD CONSTRAINT ck_sol_return_attempt_review CHECK (
    (replacement_id IS NULL AND fee_bearer='' AND operator_name='' AND decision_reason='') OR
    ((replacement_id IS NULL OR replacement_id<>payout_id) AND operator_name<>'' AND decision_reason<>'' AND
      ((outcome='absent' AND fee_bearer='none') OR (outcome='failed' AND fee_bearer IN ('payer','platform')))));

ALTER TABLE merchant_combined_base_quote
  ADD CONSTRAINT fk_combined_base_order FOREIGN KEY (order_id) REFERENCES merchant_order(id),
  ADD CONSTRAINT fk_combined_base_payer FOREIGN KEY (payer_id) REFERENCES user(id),
  ADD CONSTRAINT fk_combined_base_principal FOREIGN KEY (principal_hold_id) REFERENCES account_hold(id),
  ADD CONSTRAINT ck_combined_base_funds CHECK (balance_usd>0),
  ADD CONSTRAINT ck_combined_base_lifecycle CHECK (
    (state='offered' AND reserved_at IS NULL AND principal_hold_id IS NULL)
    OR (state IN ('reserved_unsigned','accepted','settled','failed','released')
      AND reserved_at IS NOT NULL AND reserved_at<expires_at AND principal_hold_id IS NOT NULL));
ALTER TABLE merchant_order ADD CONSTRAINT fk_order_combined_base FOREIGN KEY (combined_base_id) REFERENCES merchant_combined_base_quote(id);

ALTER TABLE merchant_combined_base_return
 ADD CONSTRAINT fk_base_return_event FOREIGN KEY (event_id) REFERENCES chain_transfer_event(id),
 ADD CONSTRAINT fk_base_return_origin FOREIGN KEY (attempt_id) REFERENCES merchant_combined_base_quote(id),
 ADD CONSTRAINT fk_base_return_hold FOREIGN KEY (fee_hold_id) REFERENCES account_hold(id),
 ADD CONSTRAINT fk_base_return_payout FOREIGN KEY (payout_id) REFERENCES base_payout(id),
 ADD CONSTRAINT ck_base_return_review CHECK ((responsibility='' AND reviewed_at IS NULL) OR (eligibility='verified' AND responsibility IN ('payer','platform') AND reviewed_at IS NOT NULL AND reviewed_by<>'' AND review_reason<>'')),
 ADD CONSTRAINT ck_base_return_consent CHECK (authorized_at IS NULL OR (responsibility='payer' AND fee_quote_idx IS NOT NULL AND usd_per_eth IS NOT NULL AND usd_per_eth>0 AND fee_cap_wei<>'' AND fee_cap_usd IS NOT NULL AND fee_cap_usd>=0 AND quote_expires_at IS NOT NULL AND authorized_at<quote_expires_at)),
 ADD CONSTRAINT ck_base_return_signed CHECK (payout_id IS NULL OR responsibility='platform' OR (authorized_at IS NOT NULL AND (fee_hold_id IS NOT NULL)=(fee_cap_usd>0))),
 ADD CONSTRAINT ck_base_return_paid CHECK ((returned_at IS NULL AND charged_usd IS NULL) OR ((returned_at IS NOT NULL OR (used_wei=fee_cap_wei AND responsibility='payer')) AND payout_id IS NOT NULL AND charged_usd IS NOT NULL AND charged_usd>=0 AND charged_usd<=COALESCE(fee_cap_usd,0)));

ALTER TABLE merchant_webhook
  ADD CONSTRAINT fk_webhook_merchant FOREIGN KEY (merchant_id) REFERENCES merchant_profile(id),
  ADD CONSTRAINT ck_webhook_version CHECK (version > 0);
ALTER TABLE merchant_delivery
  ADD CONSTRAINT fk_delivery_merchant FOREIGN KEY (merchant_id) REFERENCES merchant_webhook(merchant_id),
  ADD CONSTRAINT fk_delivery_order FOREIGN KEY (order_id) REFERENCES merchant_order(id),
  ADD CONSTRAINT ck_delivery_order CHECK ((order_id IS NULL AND order_no='' AND amount_usd=0) OR (order_id IS NOT NULL AND order_no<>'' AND amount_usd>0)),
  ADD CONSTRAINT ck_delivery_state CHECK ((state IN ('pending','sending') AND due_at IS NOT NULL) OR (state IN ('delivered','attention') AND due_at IS NULL)),
  ADD CONSTRAINT ck_delivery_attempts CHECK (attempts>=round_attempts AND round_attempts>=0 AND endpoint_version>0);
ALTER TABLE merchant_delivery_attempt
  ADD CONSTRAINT fk_attempt_delivery FOREIGN KEY (delivery_id) REFERENCES merchant_delivery(id),
  ADD CONSTRAINT ck_attempt_outcome CHECK ((outcome='sending' AND finished_at IS NULL) OR (outcome IN ('accepted','http_error','bad_ack','timeout','unreachable','unknown','endpoint_changed') AND finished_at IS NOT NULL));

ALTER TABLE merchant_balance_refund
  ADD CONSTRAINT fk_balance_refund_payment FOREIGN KEY (order_id) REFERENCES merchant_balance_payment(id),
  ADD CONSTRAINT fk_balance_refund_voucher FOREIGN KEY (voucher_id) REFERENCES ledger_voucher(id),
  ADD CONSTRAINT ck_balance_refund_amount CHECK (attempt>0 AND amount_usd>0 AND reason<>''),
  ADD CONSTRAINT ck_balance_refund_state CHECK (
    (state IN ('awaiting_funds','pending') AND voucher_id IS NULL AND reviewed_at IS NULL AND review_reason='') OR
    (state='rejected' AND voucher_id IS NULL AND reviewed_at IS NOT NULL AND review_reason<>'') OR
    (state='refunded' AND voucher_id IS NOT NULL AND reviewed_at IS NOT NULL AND review_reason<>''));
ALTER TABLE merchant_payable ADD CONSTRAINT ck_merchant_refund_held CHECK (refund_held_usd BETWEEN 0 AND balance_usd);
ALTER TABLE merchant_delivery
  ADD CONSTRAINT fk_delivery_refund FOREIGN KEY (refund_id) REFERENCES merchant_balance_refund(id),
  ADD CONSTRAINT ck_delivery_refund CHECK ((event_version=1 AND refund_id IS NULL) OR (event_version=2 AND refund_id IS NOT NULL AND order_id IS NOT NULL));

ALTER TABLE merchant_payable
  ADD CONSTRAINT ck_merchant_settlement_held CHECK (
    settlement_held_usd>=0 AND refund_held_usd+settlement_held_usd<=balance_usd);
ALTER TABLE merchant_sol_settlement_quote
  ADD CONSTRAINT fk_sol_quote_settlement FOREIGN KEY (settlement_id) REFERENCES merchant_sol_settlement (id),
  ADD CONSTRAINT ck_sol_settlement_quote CHECK (previous_id>=0 AND ((usd_per_ton='' AND estimated_funding_nano=0 AND sent_nano=0 AND estimated_gain_nano=0 AND fee_cap_nano=0 AND estimated_fee_nano=0 AND (
    (energy_limit_sun=0 AND estimated_energy_sun=0 AND usd_per_trx='' AND net_sun=0 AND fee_cap_sun=0 AND estimated_fee_sun=0
      AND activation_fee_sun=0 AND first_receipt_fee_sun=0 AND (
      (net_wei=0 AND first_receipt_fee_wei=0 AND fee_cap_wei=0 AND usd_per_eth='' AND fee_cap_lamports>0
        AND ((net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0)
         OR (net_lamports=0 AND net_token_atoms>0 AND usd_per_token<>'' AND funding_cap_lamports>=0)))
      OR (net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol='' AND funding_cap_lamports=0
        AND fee_cap_wei>0 AND usd_per_eth<>'' AND (
          (net_wei>0 AND net_token_atoms=0 AND usd_per_token='' AND first_receipt_fee_wei=0 AND fee_policy='base_eth_actual_shared_v1')
          OR (net_wei=0 AND net_token_atoms>0 AND usd_per_token<>'' AND first_receipt_fee_wei BETWEEN 0 AND fee_cap_wei AND fee_policy='base_usdc_actual_shared_v1')))))
    OR (net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol=''
      AND funding_cap_lamports=0 AND net_wei=0 AND fee_cap_wei=0 AND first_receipt_fee_wei=0 AND usd_per_eth=''
      AND fee_cap_sun>0 AND usd_per_trx<>'' AND estimated_fee_sun BETWEEN 0 AND fee_cap_sun
      AND ((fee_policy='nile_trx_actual_shared_v1' AND net_sun>0 AND net_token_atoms=0 AND usd_per_token=''
        AND energy_limit_sun=0 AND estimated_energy_sun=0 AND activation_fee_sun BETWEEN 0 AND estimated_fee_sun
        AND first_receipt_fee_sun BETWEEN 0 AND estimated_fee_sun)
       OR (fee_policy='nile_usdt_actual_shared_v1' AND net_sun=0 AND net_token_atoms>0 AND usd_per_token<>'' AND activation_fee_sun=0
        AND energy_limit_sun>0 AND energy_limit_sun<fee_cap_sun AND estimated_energy_sun BETWEEN 0 AND energy_limit_sun
        AND first_receipt_fee_sun BETWEEN 0 AND estimated_energy_sun
        AND estimated_fee_sun-estimated_energy_sun BETWEEN 0 AND fee_cap_sun-energy_limit_sun)))))
    OR (usd_per_ton<>''
     AND fee_cap_nano>0 AND estimated_fee_nano BETWEEN 0 AND fee_cap_nano
     AND net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol=''
     AND funding_cap_lamports=0 AND net_wei=0 AND fee_cap_wei=0 AND first_receipt_fee_wei=0 AND usd_per_eth=''
     AND energy_limit_sun=0 AND estimated_energy_sun=0 AND usd_per_trx='' AND net_sun=0 AND fee_cap_sun=0
     AND estimated_fee_sun=0 AND activation_fee_sun=0 AND first_receipt_fee_sun=0 AND (
       (fee_policy='ton_actual_shared_v1' AND sent_nano>0 AND estimated_gain_nano BETWEEN 1 AND sent_nano
        AND net_token_atoms=0 AND usd_per_token='' AND estimated_funding_nano=0)
       OR (fee_policy='ton_usdt_actual_shared_v1' AND sent_nano=0 AND estimated_gain_nano=0
        AND net_token_atoms>0 AND usd_per_token<>'' AND estimated_funding_nano BETWEEN 0 AND fee_cap_nano-estimated_fee_nano))))
    AND fee_policy<>'' AND (accepted_at IS NULL OR accepted_at<expires_at));
ALTER TABLE merchant_sol_settlement
  ADD CONSTRAINT fk_sol_settlement_address FOREIGN KEY (merchant_id,address_version)
    REFERENCES merchant_settlement_address (merchant_id,version),
  ADD CONSTRAINT ck_sol_settlement_terms CHECK (amount_usd>0 AND sender<>recipient AND ((usd_per_ton='' AND estimated_funding_nano=0 AND actual_funding_nano=0 AND sent_nano=0 AND estimated_gain_nano=0 AND fee_cap_nano=0 AND estimated_fee_nano=0
     AND ton_public_key='' AND used_fee_nano=0 AND network_fee_nano=0 AND request_fee_nano=0
     AND actual_gain_nano=0 AND platform_storage_nano=0 AND ton_intent_id IS NULL AND (
    (energy_limit_sun=0 AND estimated_energy_sun=0 AND usd_per_trx='' AND net_sun=0 AND fee_cap_sun=0 AND estimated_fee_sun=0
      AND activation_fee_sun=0 AND first_receipt_fee_sun=0 AND request_fee_sun=0 AND used_fee_sun=0 AND network_fee_sun=0 AND tron_payout_id IS NULL AND (
      (network='solana-devnet' AND net_wei=0 AND first_receipt_fee_wei=0 AND fee_cap_wei=0 AND usd_per_eth='' AND fee_cap_lamports>0 AND base_payout_id IS NULL
        AND used_fee_wei=0 AND network_fee_wei=0 AND request_fee_wei=0 AND (
         (asset_id='solana-devnet:sol' AND net_lamports>0 AND net_token_atoms=0 AND usd_per_token='' AND funding_cap_lamports=0 AND funded_lamports=0)
         OR ((asset_id='solana-devnet:usdc' OR asset_id LIKE 'solana-devnet:usdt:_%') AND net_lamports=0 AND net_token_atoms>0
           AND usd_per_token<>'' AND funding_cap_lamports>=0 AND funded_lamports>=0 AND (funded_lamports=0 OR state='settled'))))
      OR (network='base-sepolia' AND net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol=''
        AND funding_cap_lamports=0 AND fee_cap_wei>0 AND usd_per_eth<>'' AND (
          (asset_id='base-sepolia:eth' AND net_wei>0 AND net_token_atoms=0 AND usd_per_token='' AND first_receipt_fee_wei=0)
          OR (asset_id='base-sepolia:usdc' AND net_wei=0 AND net_token_atoms>0 AND usd_per_token<>'' AND first_receipt_fee_wei BETWEEN 0 AND fee_cap_wei))
        AND payout_id IS NULL AND request_fee_lamports=0 AND funded_lamports=0 AND used_fee_lamports=0 AND network_fee_lamports=0
        AND used_fee_wei>=0 AND network_fee_wei>=used_fee_wei AND request_fee_wei>=0)))
    OR (network='tron-nile' AND payout_id IS NULL AND base_payout_id IS NULL
      AND request_fee_wei=0 AND used_fee_wei=0 AND network_fee_wei=0 AND request_fee_lamports=0
      AND used_fee_lamports=0 AND network_fee_lamports=0 AND funded_lamports=0
      AND used_fee_sun>=0 AND network_fee_sun>=used_fee_sun AND request_fee_sun>=0
      AND net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol=''
      AND funding_cap_lamports=0 AND net_wei=0 AND fee_cap_wei=0 AND first_receipt_fee_wei=0 AND usd_per_eth=''
      AND fee_cap_sun>0 AND usd_per_trx<>'' AND estimated_fee_sun BETWEEN 0 AND fee_cap_sun
      AND ((asset_id='tron-nile:trx' AND net_sun>0 AND net_token_atoms=0 AND usd_per_token=''
        AND energy_limit_sun=0 AND estimated_energy_sun=0 AND activation_fee_sun BETWEEN 0 AND estimated_fee_sun
        AND first_receipt_fee_sun BETWEEN 0 AND estimated_fee_sun)
       OR (asset_id='tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn' AND net_sun=0 AND net_token_atoms>0 AND usd_per_token<>'' AND activation_fee_sun=0
        AND energy_limit_sun>0 AND energy_limit_sun<fee_cap_sun AND estimated_energy_sun BETWEEN 0 AND energy_limit_sun
        AND first_receipt_fee_sun BETWEEN 0 AND estimated_energy_sun
        AND estimated_fee_sun-estimated_energy_sun BETWEEN 0 AND fee_cap_sun-energy_limit_sun)))))
    OR (usd_per_ton<>''
     AND fee_cap_nano>0 AND estimated_fee_nano BETWEEN 0 AND fee_cap_nano
     AND net_lamports=0 AND fee_cap_lamports=0 AND usd_per_sol=''
     AND funding_cap_lamports=0 AND net_wei=0 AND fee_cap_wei=0 AND first_receipt_fee_wei=0 AND usd_per_eth=''
     AND energy_limit_sun=0 AND estimated_energy_sun=0 AND usd_per_trx='' AND net_sun=0 AND fee_cap_sun=0
     AND estimated_fee_sun=0 AND activation_fee_sun=0 AND first_receipt_fee_sun=0
     AND network='ton-testnet' AND payout_id IS NULL AND base_payout_id IS NULL AND tron_payout_id IS NULL
     AND request_fee_wei=0 AND used_fee_wei=0 AND network_fee_wei=0 AND request_fee_lamports=0
     AND used_fee_lamports=0 AND network_fee_lamports=0 AND funded_lamports=0 AND request_fee_sun=0 AND used_fee_sun=0 AND network_fee_sun=0
     AND used_fee_nano>=0 AND network_fee_nano>=0 AND network_fee_nano>=used_fee_nano-actual_funding_nano AND request_fee_nano>=0 AND platform_storage_nano>=0
     AND (
       (asset_id='ton-testnet:ton' AND sent_nano>0 AND estimated_gain_nano BETWEEN 1 AND sent_nano
        AND net_token_atoms=0 AND usd_per_token='' AND estimated_funding_nano=0 AND actual_funding_nano=0
        AND ((state='settled' AND actual_gain_nano>0) OR (state<>'settled' AND actual_gain_nano=0)))
       OR (asset_id='ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e' AND sent_nano=0 AND estimated_gain_nano=0 AND actual_gain_nano=0
        AND net_token_atoms>0 AND usd_per_token<>'' AND estimated_funding_nano BETWEEN 0 AND fee_cap_nano-estimated_fee_nano
        AND actual_funding_nano>=0 AND (actual_funding_nano=0 OR state='settled')))))),
  ADD CONSTRAINT fk_sol_settlement_quote FOREIGN KEY (id,accepted_quote_id)
    REFERENCES merchant_sol_settlement_quote (settlement_id,id),
  ADD CONSTRAINT ck_sol_settlement_review CHECK (
    (state='quoted' AND submitted_at IS NULL AND accepted_quote_id IS NULL) OR
    (state IN ('pending','approved','requested','paying','fee_review','retry_ready','settled','failed','rejected') AND submitted_at IS NOT NULL AND submitted_at<expires_at)),
  ADD CONSTRAINT ck_sol_settlement_decision CHECK (
    (state IN ('quoted','pending') AND reviewed_at IS NULL AND review_reason='') OR
    (state IN ('approved','requested','paying','fee_review','retry_ready','settled','failed','rejected') AND reviewed_at IS NOT NULL AND review_reason<>'')),
  ADD CONSTRAINT ck_sol_settlement_request CHECK (
    (state NOT IN ('approved','requested','paying','fee_review','retry_ready','settled','failed') OR accepted_quote_id IS NOT NULL) AND
    ((state IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NOT NULL AND (request_fee_lamports>0 OR request_fee_wei>0 OR request_fee_sun>0 OR request_fee_nano>0)) OR
     (state NOT IN ('requested','paying','fee_review','retry_ready','settled','failed') AND requested_at IS NULL AND request_fee_lamports=0 AND request_fee_wei=0 AND request_fee_sun=0 AND request_fee_nano=0))),
  ADD CONSTRAINT ck_sol_settlement_execution CHECK (
    (state IN ('paying','fee_review','retry_ready','settled','failed') AND (payout_id IS NOT NULL OR base_payout_id IS NOT NULL OR tron_payout_id IS NOT NULL OR ton_intent_id IS NOT NULL) AND payout_signature<>'') OR
    (state NOT IN ('paying','fee_review','retry_ready','settled','failed') AND payout_id IS NULL AND base_payout_id IS NULL AND tron_payout_id IS NULL AND ton_intent_id IS NULL AND payout_signature='')),
  ADD CONSTRAINT ck_sol_settlement_accounting CHECK (
    charged_usd>=0 AND charged_usd<=amount_usd AND used_fee_lamports>=0 AND network_fee_lamports>=used_fee_lamports AND
    ((state IN ('settled','failed'))=(closed_at IS NOT NULL))),
  ADD CONSTRAINT fk_settlement_ton_intent FOREIGN KEY (ton_intent_id) REFERENCES chain_send_intent (id),
  ADD CONSTRAINT fk_settlement_nile_payout FOREIGN KEY (tron_payout_id) REFERENCES tron_payout (id),
  ADD CONSTRAINT fk_settlement_base_payout FOREIGN KEY (base_payout_id) REFERENCES base_payout (id),
  ADD CONSTRAINT fk_sol_settlement_payout FOREIGN KEY (payout_id) REFERENCES solana_payout (id);
ALTER TABLE merchant_ton_settlement_attempt
  ADD CONSTRAINT fk_ton_settlement_payment FOREIGN KEY (intent_id) REFERENCES chain_send_intent (id),
  ADD CONSTRAINT fk_ton_settlement_quote FOREIGN KEY (settlement_id,quote_id) REFERENCES merchant_sol_settlement_quote (settlement_id,id),
  ADD CONSTRAINT fk_ton_settlement_voucher FOREIGN KEY (voucher_id) REFERENCES ledger_voucher (id),
  ADD CONSTRAINT ck_ton_settlement_cost CHECK (budget_nano>0 AND storage_nano>=0 AND (platform_shortfall=0 OR merchant_nano=0) AND merchant_nano>=0 AND merchant_nano<=budget_nano
    AND funding_nano>=0 AND (funding_nano=0 OR jetton_evidence IS NOT NULL)
    AND (jetton_evidence IS NULL OR (failure_json IS NULL AND actual_nano IS NOT NULL))
    AND ((actual_nano IS NULL AND merchant_nano=0) OR (actual_nano IS NOT NULL AND actual_nano>=0 AND actual_nano>=merchant_nano-funding_nano)));
ALTER TABLE merchant_nile_settlement_attempt
  ADD CONSTRAINT fk_nile_settlement_payment FOREIGN KEY (payout_id) REFERENCES tron_payout (id),
  ADD CONSTRAINT fk_nile_settlement_quote FOREIGN KEY (settlement_id,quote_id) REFERENCES merchant_sol_settlement_quote (settlement_id,id),
  ADD CONSTRAINT fk_nile_settlement_voucher FOREIGN KEY (voucher_id) REFERENCES ledger_voucher (id),
  ADD CONSTRAINT ck_nile_settlement_cost CHECK (budget_sun>0 AND merchant_sun>=0 AND merchant_sun<=budget_sun
    AND ((actual_sun IS NULL AND merchant_sun=0) OR (actual_sun IS NOT NULL AND actual_sun>=merchant_sun)));
ALTER TABLE merchant_base_settlement_attempt
  ADD CONSTRAINT fk_base_settlement_payment FOREIGN KEY (payout_id) REFERENCES base_payout (id),
  ADD CONSTRAINT fk_base_settlement_quote FOREIGN KEY (settlement_id,quote_id) REFERENCES merchant_sol_settlement_quote (settlement_id,id),
  ADD CONSTRAINT fk_base_settlement_voucher FOREIGN KEY (voucher_id) REFERENCES ledger_voucher (id),
  ADD CONSTRAINT ck_base_settlement_cost CHECK (budget_wei>0 AND merchant_wei>=0 AND merchant_wei<=budget_wei
    AND ((actual_wei IS NULL AND merchant_wei=0) OR (actual_wei IS NOT NULL AND actual_wei>=merchant_wei)));
ALTER TABLE merchant_sol_settlement_attempt
  ADD CONSTRAINT fk_sol_attempt_payment FOREIGN KEY (payout_id) REFERENCES solana_payout (id),
  ADD CONSTRAINT fk_sol_attempt_quote FOREIGN KEY (settlement_id,quote_id) REFERENCES merchant_sol_settlement_quote (settlement_id,id),
  ADD CONSTRAINT fk_sol_attempt_voucher FOREIGN KEY (voucher_id) REFERENCES ledger_voucher (id),
  ADD CONSTRAINT ck_sol_attempt_fee CHECK (network_fee>=merchant_fee AND merchant_fee>=0 AND blockhash_slot>0);

ALTER TABLE merchant_sol_evidence_review
  ADD CONSTRAINT ck_exception_evidence_review CHECK (
    attempt_kind IN ('payment','refund','base_payment','base_refund','ton_payment','ton_refund','receipt','sol_credit','withdrawal','out_sol','out_base','out_ton','settlement') AND source_id>0 AND signature<>'' AND revision>0
    AND operator_name<>'' AND owner_name<>'' AND missing_evidence<>'' AND next_check_at>created_at);

ALTER TABLE `treasury_move`
  ADD CONSTRAINT `ck_move_details` CHECK (
    `purpose` IN ('sweep','rebalance') AND `sender`<>`recipient` AND `applicant_id`>0 AND `reason`<>''
    AND ((`network`='solana-devnet' AND `fee_lamports`>0 AND `funding_lamports`>=0 AND `base_payout_id` IS NULL
          AND `fee_wei`='' AND `actual_fee_wei`='' AND CHAR_LENGTH(`amount_atoms`)<=20)
      OR (`network`='base-sepolia' AND `asset_id` IN ('base-sepolia:eth','base-sepolia:usdc') AND `payout_id` IS NULL
          AND `fee_lamports`=0 AND `funding_lamports`=0 AND `actual_fee_lamports`=0 AND `funded_lamports`=0
          AND REGEXP_LIKE(`fee_wei`,'^[1-9][0-9]{0,77}$'))
      OR (`network` IN ('tron-nile','ton-testnet') AND `payout_id` IS NULL AND `base_payout_id` IS NULL
          AND `fee_lamports`=0 AND `funding_lamports`=0 AND `actual_fee_lamports`=0 AND `funded_lamports`=0
          AND `fee_wei`='' AND `actual_fee_wei`=''))),
  ADD CONSTRAINT `ck_move_ton` CHECK (
    (`network`<>'ton-testnet' AND `ton_intent_id` IS NULL AND `fee_cap_nano`=0 AND `estimated_fee_nano`=0
      AND `estimated_gain_nano`=0 AND `estimated_funding_nano`=0 AND `actual_fee_nano` IS NULL
      AND `actual_gain_nano`=0 AND `funded_nano`=0 AND `storage_nano`=0 AND `jetton_evidence` IS NULL)
    OR (`network`='ton-testnet' AND `fee_cap_nano`>0 AND `estimated_fee_nano` BETWEEN 0 AND `fee_cap_nano`
      AND `estimated_funding_nano` BETWEEN 0 AND `fee_cap_nano`-`estimated_fee_nano`
      AND `funded_nano`>=0 AND `storage_nano`>=0
      AND (`actual_fee_nano` IS NOT NULL OR (`storage_nano`=0 AND `funded_nano`=0))
      AND (`state`='delivered' OR `funded_nano`=0)
      AND ((`asset_id`='ton-testnet:ton' AND `estimated_funding_nano`=0 AND `funded_nano`=0 AND `jetton_evidence` IS NULL
            AND `estimated_gain_nano` BETWEEN 1 AND CAST(`amount_atoms` AS DECIMAL(38,0))
            AND ((`state`='delivered' AND `actual_gain_nano` BETWEEN 1 AND CAST(`amount_atoms` AS DECIMAL(38,0)))
              OR (`state`<>'delivered' AND `actual_gain_nano`=0)))
        OR (`asset_id`='ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e'
            AND `estimated_gain_nano`=0 AND `actual_gain_nano`=0 AND ((`state`='delivered')=(`jetton_evidence` IS NOT NULL)))))),
  ADD CONSTRAINT `ck_move_nile` CHECK (
    (`network`<>'tron-nile' AND `tron_payout_id` IS NULL AND `fee_cap_sun`=0 AND `estimated_fee_sun`=0
      AND `energy_limit_sun`=0 AND `activation_fee_sun`=0 AND `first_receipt_fee_sun`=0 AND `actual_fee_sun` IS NULL)
    OR (`network`='tron-nile' AND `fee_cap_sun`>0 AND `estimated_fee_sun` BETWEEN 0 AND `fee_cap_sun`
      AND `first_receipt_fee_sun` BETWEEN 0 AND `estimated_fee_sun`
      AND ((`asset_id`='tron-nile:trx' AND `energy_limit_sun`=0 AND `activation_fee_sun` BETWEEN 0 AND `estimated_fee_sun`)
        OR (`asset_id`='tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn' AND `activation_fee_sun`=0 AND `energy_limit_sun`>0 AND `energy_limit_sun`<`fee_cap_sun`)))),

  ADD CONSTRAINT `ck_move_state` CHECK (
    ((`state` IN ('pending','approved','sending') AND `active_sender` IS NOT NULL AND `active_sender`=`sender`)
      OR (`state` IN ('rejected','cancelled','delivered','failed') AND `active_sender` IS NULL))
    AND ((`state`='cancelled')=(`cancel_reason`<>''))
    AND ((`state` IN ('pending','cancelled') AND `reviewer_id`=0 AND `reviewed_at` IS NULL AND `review_reason`='')
      OR (`state` IN ('approved','rejected','cancelled','sending','delivered','failed') AND `reviewer_id`>0 AND `reviewer_id`<>`applicant_id` AND `reviewed_at` IS NOT NULL AND `review_reason`<>''))),
  ADD CONSTRAINT `ck_move_execution` CHECK (
    ((`state` IN ('sending','delivered','failed') AND COALESCE(`payout_id`,`base_payout_id`,`tron_payout_id`,`ton_intent_id`) IS NOT NULL AND `payout_signature`<>'')
      OR (`state` NOT IN ('sending','delivered','failed') AND `payout_id` IS NULL AND `base_payout_id` IS NULL AND `tron_payout_id` IS NULL AND `ton_intent_id` IS NULL AND `payout_signature`=''))
    AND ((`state` IN ('delivered','failed') AND `finished_at` IS NOT NULL
          AND ((`actual_fee_nano` IS NOT NULL AND `actual_fee_nano`>=0) OR (`actual_fee_sun` IS NOT NULL AND `actual_fee_sun`>=0) OR `actual_fee_lamports`>0 OR REGEXP_LIKE(`actual_fee_wei`,'^[1-9][0-9]{0,77}$')))
      OR (`state` NOT IN ('delivered','failed') AND `finished_at` IS NULL AND `actual_fee_nano` IS NULL AND `actual_fee_sun` IS NULL AND `actual_fee_lamports`=0 AND `actual_fee_wei`=''))
    AND ((`state`='failed')=(`failure_evidence` IS NOT NULL))
    AND `funded_lamports`>=0 AND (`state`='delivered' OR `funded_lamports`=0));
