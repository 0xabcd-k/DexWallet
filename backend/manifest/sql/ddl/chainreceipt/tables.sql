CREATE TABLE `chain_observed_transaction` (
    `id` BIGINT NOT NULL AUTO_INCREMENT,
    `network` VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `signature` VARCHAR(88) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `slot` BIGINT NOT NULL,
    `fee_payer` VARCHAR(68) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `fee_atoms` VARCHAR(78) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `block_hash` VARCHAR(66) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '',
    `execution_fee_atoms` VARCHAR(78) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '',
    `l1_fee_atoms` VARCHAR(78) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '',
    `operator_fee_atoms` VARCHAR(78) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '',
    `fingerprint` CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `evidence_json` MEDIUMTEXT NOT NULL,
    `call_trace_fingerprint` CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '',
    `call_trace_json` MEDIUMTEXT NULL,
    `created_at` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (`id`),
    UNIQUE KEY `uk_chain_observed_transaction` (`network`, `signature`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `chain_transfer_event` (
    `id` BIGINT NOT NULL AUTO_INCREMENT,
    `transaction_id` BIGINT NOT NULL,
    `event_kind` VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'solana_instruction',
    `instruction_index` INT NOT NULL,
    `asset_id` VARCHAR(180) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `program_id` VARCHAR(68) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `mint` VARCHAR(68) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `decimals` INT NOT NULL,
    `source_account` VARCHAR(68) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `source_owner` VARCHAR(68) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `recipient_account` VARCHAR(68) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `recipient_owner` VARCHAR(68) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `amount_atoms` VARCHAR(78) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `created_at` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (`id`),
    UNIQUE KEY `uk_chain_transfer_event` (`transaction_id`, `event_kind`, `instruction_index`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `chain_receive_address` (
    `id` BIGINT NOT NULL AUTO_INCREMENT,
    `network` VARCHAR(32) NOT NULL,
    `owner` VARCHAR(68) NOT NULL,
    `route` VARCHAR(16) NOT NULL,
    `created_at` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (`id`),
    UNIQUE KEY `uk_receive_owner` (`network`,`owner`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `chain_receive_request` (
    `id` BIGINT NOT NULL AUTO_INCREMENT,
    `request_key` VARCHAR(64) NOT NULL,
    `address_id` BIGINT NOT NULL,
    `payment_reference` VARCHAR(35) NOT NULL,
    `purpose` VARCHAR(20) NOT NULL,
    `beneficiary_id` BIGINT NOT NULL,
    `payer_owner` VARCHAR(68) NOT NULL,
    `asset_id` VARCHAR(180) NOT NULL,
    `amount_atoms` VARCHAR(78) NOT NULL,
    `opens_at` BIGINT NOT NULL,
    `expires_at` BIGINT NOT NULL,
    `matched_event_id` BIGINT NULL,
    `created_at` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (`id`),
    UNIQUE KEY `uk_receive_request` (`request_key`),
    UNIQUE KEY `uk_receive_route` (`address_id`,`payment_reference`),
    UNIQUE KEY `uk_receive_event` (`matched_event_id`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `ton_receive_cursor` (
    `id` BIGINT NOT NULL AUTO_INCREMENT,
    `address_id` BIGINT NOT NULL,
    `asset_id` VARCHAR(180) NOT NULL,
    `starts_at` BIGINT NOT NULL,
    `scan_account` VARCHAR(68) NOT NULL DEFAULT '',
    `last_lt` BIGINT NOT NULL DEFAULT 0,
    `last_hash` VARCHAR(64) NOT NULL DEFAULT '',
    `next_poll` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (`id`),
    UNIQUE KEY `uk_ton_receive_stream` (`address_id`,`asset_id`),
    KEY `idx_ton_receive_poll` (`next_poll`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `ton_receive_candidate` (
    `id` BIGINT NOT NULL AUTO_INCREMENT,
    `cursor_id` BIGINT NOT NULL,
    `tx_lt` BIGINT NOT NULL,
    `tx_hash` CHAR(64) NOT NULL,
    `tx_time` BIGINT NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'pending',
    `attempts` BIGINT NOT NULL DEFAULT 0,
    `next_try` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    `detail` VARCHAR(512) NOT NULL DEFAULT '',
    PRIMARY KEY (`id`),
    UNIQUE KEY `uk_ton_receive_lt` (`cursor_id`,`tx_lt`),
    KEY `idx_ton_receive_due` (`status`,`next_try`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `solana_receive_cursor` (
    `id` BIGINT NOT NULL,
    `last_slot` BIGINT NOT NULL,
    `last_hash` VARCHAR(44) NOT NULL,
    PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `solana_receive_candidate` (
    `id` BIGINT NOT NULL AUTO_INCREMENT,
    `request_id` BIGINT NULL,
    `signature` VARCHAR(88) NOT NULL,
    `slot` BIGINT NOT NULL,
    `block_time` BIGINT NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'pending',
    `matched_events` INT NOT NULL DEFAULT 0,
    `unmatched_events` INT NOT NULL DEFAULT 0,
    `attempts` BIGINT NOT NULL DEFAULT 0,
    `next_try` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    `detail` VARCHAR(512) CHARACTER SET utf8mb4 NOT NULL DEFAULT '',
    `combined_collector` VARCHAR(44) NULL,
    PRIMARY KEY (`id`),
    UNIQUE KEY `uk_sol_receive_request_tx` (`request_id`,`signature`),
    UNIQUE KEY `uk_sol_receive_combined_tx` (`combined_collector`,`signature`),
    KEY `idx_sol_receive_due` (`status`,`next_try`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `base_receive_cursor` (
    `asset_id` VARCHAR(64) NOT NULL,
    `height` BIGINT NOT NULL,
    `block_hash` CHAR(66) NOT NULL,
    PRIMARY KEY (`asset_id`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `base_receive_candidate` (
    `id` BIGINT NOT NULL AUTO_INCREMENT,
    `request_id` BIGINT NULL,
    `combined_quote_idx` CHAR(32) NULL,
    `tx_hash` CHAR(66) NOT NULL,
    `event_kind` VARCHAR(16) NOT NULL,
    `event_index` INT NOT NULL,
    `amount_atoms` VARCHAR(78) NOT NULL,
    `height` BIGINT NOT NULL,
    `block_hash` CHAR(66) NOT NULL,
    `block_time` BIGINT NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'pending',
    `attempts` BIGINT NOT NULL DEFAULT 0,
    `next_try` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    `detail` VARCHAR(512) CHARACTER SET utf8mb4 NOT NULL DEFAULT '',
    PRIMARY KEY (`id`),
    UNIQUE KEY `uk_base_receive_event` (`tx_hash`,`event_kind`,`event_index`),
    KEY `idx_base_receive_due` (`status`,`next_try`,`id`),
    KEY `idx_base_receive_request` (`request_id`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `tron_receive_cursor` (
    `asset_id` VARCHAR(180) NOT NULL,
    `height` BIGINT NOT NULL,
    `block_hash` CHAR(64) NOT NULL,
    PRIMARY KEY (`asset_id`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE `chain_receipt_surplus` (
    `event_id` BIGINT NOT NULL,
    `excess_atoms` VARCHAR(78) NOT NULL,
    split_event_id BIGINT NULL,
    refund_request_id BIGINT NULL,
    return_kind VARCHAR(12) NOT NULL DEFAULT '',
    `created_at` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (`event_id`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE chain_sol_surplus_return (
    event_id BIGINT NOT NULL,
    responsibility VARCHAR(12) NOT NULL,
    state VARCHAR(16) NOT NULL,
    pending_atoms VARCHAR(20) NOT NULL,
    charged_atoms BIGINT NOT NULL DEFAULT 0,
    asset_id VARCHAR(96) NOT NULL DEFAULT 'solana-devnet:sol',
    payout_id BIGINT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (event_id),
    UNIQUE KEY uk_surplus_current_payout (payout_id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE chain_sol_surplus_attempt (
    payout_id BIGINT NOT NULL,
    event_id BIGINT NOT NULL,
    previous_id BIGINT NOT NULL,
    gross_atoms VARCHAR(20) NOT NULL,
    prior_charge BIGINT NOT NULL,
    quoted_fee BIGINT NOT NULL,
    sol_usd VARCHAR(64) NOT NULL DEFAULT '',
    token_usd VARCHAR(64) NOT NULL DEFAULT '',
    quoted_funding BIGINT NOT NULL DEFAULT 0,
    fee_cap BIGINT NOT NULL,
    valid_until BIGINT NOT NULL,
    wallet_signature VARCHAR(88) NOT NULL,
    network_fee BIGINT NULL,
    failure_json JSON NULL,
    fee_bearer VARCHAR(12) NOT NULL DEFAULT '',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (payout_id),
    UNIQUE KEY uk_surplus_predecessor (event_id,previous_id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE chain_sol_surplus_consent (
    event_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    previous_id BIGINT NOT NULL,
    quote_idx CHAR(32) NOT NULL,
    sponsor VARCHAR(44) NOT NULL,
    quoted_fee BIGINT NOT NULL,
    sol_usd VARCHAR(64) NOT NULL DEFAULT '',
    token_usd VARCHAR(64) NOT NULL DEFAULT '',
    quoted_funding BIGINT NOT NULL DEFAULT 0,
    valid_until BIGINT NOT NULL,
    wallet_signature VARCHAR(88) NOT NULL DEFAULT '',
    accepted_at DATETIME(6) NULL,
    PRIMARY KEY (event_id),
    UNIQUE KEY uk_sol_surplus_quote (quote_idx),
    KEY idx_sol_surplus_consent_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE chain_base_surplus_return (
    event_id BIGINT NOT NULL,
    asset_id VARCHAR(32) NOT NULL DEFAULT 'base-sepolia:eth',
    responsibility VARCHAR(12) NOT NULL,
    state VARCHAR(16) NOT NULL,
    pending_atoms VARCHAR(78) NOT NULL,
    charged_atoms VARCHAR(78) NOT NULL DEFAULT '0',
    payout_id BIGINT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (event_id),
    UNIQUE KEY uk_base_surplus_current (payout_id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE chain_base_surplus_attempt (
    id BIGINT NOT NULL AUTO_INCREMENT,
    event_id BIGINT NOT NULL,
    previous_id BIGINT NOT NULL,
    quote_idx CHAR(32) NOT NULL,
    user_id BIGINT NOT NULL,
    sponsor VARCHAR(42) NOT NULL,
    gross_atoms VARCHAR(78) NOT NULL,
    prior_atoms VARCHAR(78) NOT NULL,
    eth_usd VARCHAR(64) NOT NULL DEFAULT '',
    usdc_usd VARCHAR(64) NOT NULL DEFAULT '',
    budget_wei VARCHAR(78) NOT NULL,
    valid_until BIGINT NOT NULL,
    wallet_signature VARCHAR(132) NOT NULL DEFAULT '',
    payout_id BIGINT NULL,
    actual_wei VARCHAR(78) NULL,
    failure_json JSON NULL,
    fee_bearer VARCHAR(12) NOT NULL DEFAULT '',
    PRIMARY KEY (id),
    UNIQUE KEY uk_base_surplus_quote (quote_idx),
    UNIQUE KEY uk_base_surplus_predecessor (event_id,previous_id),
    UNIQUE KEY uk_base_surplus_payout (payout_id),
    KEY idx_base_surplus_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE chain_ton_surplus_return (
    event_id BIGINT NOT NULL,
    asset_id VARCHAR(100) NOT NULL DEFAULT 'ton-testnet:ton',
    responsibility VARCHAR(12) NOT NULL,
    state VARCHAR(16) NOT NULL,
    pending_atoms BIGINT NOT NULL,
    charged_atoms BIGINT NOT NULL DEFAULT 0,
    intent_id BIGINT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (event_id),
    UNIQUE KEY uk_ton_surplus_current (intent_id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE chain_ton_surplus_attempt (
    id BIGINT NOT NULL AUTO_INCREMENT,
    event_id BIGINT NOT NULL,
    previous_id BIGINT NOT NULL,
    quote_idx CHAR(32) NOT NULL,
    user_id BIGINT NOT NULL,
    sponsor VARCHAR(66) NOT NULL,
    public_key CHAR(64) NOT NULL,
    gross_atoms BIGINT NOT NULL,
    prior_atoms BIGINT NOT NULL,
    ton_usd VARCHAR(64) NOT NULL DEFAULT '',
    usdt_usd VARCHAR(64) NOT NULL DEFAULT '',
    estimated_fee_nano BIGINT NOT NULL DEFAULT 0,
    estimated_funding_nano BIGINT NOT NULL DEFAULT 0,
    budget_nano BIGINT NOT NULL,
    estimated_gain_atoms BIGINT NOT NULL,
    valid_until BIGINT NOT NULL,
    wallet_signature VARCHAR(128) NOT NULL DEFAULT '',
    intent_id BIGINT NULL,
    actual_nano BIGINT NULL,
    storage_nano BIGINT NOT NULL DEFAULT 0,
    funding_nano BIGINT NOT NULL DEFAULT 0,
    jetton_evidence MEDIUMTEXT NULL,
    gain_atoms BIGINT NOT NULL DEFAULT 0,
    failure_json JSON NULL,
    platform_shortfall BOOLEAN NOT NULL DEFAULT FALSE,
    fee_bearer VARCHAR(12) NOT NULL DEFAULT '',
    PRIMARY KEY (id),
    UNIQUE KEY uk_ton_surplus_quote (quote_idx),
    UNIQUE KEY uk_ton_surplus_predecessor (event_id,previous_id),
    UNIQUE KEY uk_ton_surplus_intent (intent_id),
    KEY idx_ton_surplus_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE chain_receipt_supplement (
    request_id BIGINT NOT NULL,
    first_event_id BIGINT NOT NULL,
    second_event_id BIGINT NOT NULL,
    first_revision BIGINT NOT NULL,
    second_revision BIGINT NOT NULL,
    proposal_idx CHAR(32) NOT NULL,
    user_id BIGINT NULL,
    wallet_signature VARCHAR(132) NOT NULL DEFAULT '',
    signed_until BIGINT NOT NULL DEFAULT 0,
    confirmed_at DATETIME(6) NULL,
    network VARCHAR(32) NOT NULL DEFAULT 'solana-devnet',
    wallet_public_key VARCHAR(64) NOT NULL DEFAULT '',
    PRIMARY KEY (request_id),
    UNIQUE KEY uk_sol_supplement_first (first_event_id),
    UNIQUE KEY uk_sol_supplement_second (second_event_id),
    UNIQUE KEY uk_sol_supplement_proposal (proposal_idx),
    KEY idx_sol_supplement_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

CREATE TABLE chain_receipt_shortfall (
    id BIGINT NOT NULL AUTO_INCREMENT,
    request_id BIGINT NOT NULL,
    first_event_id BIGINT NOT NULL,
    first_revision BIGINT NOT NULL,
    previous_id BIGINT NOT NULL DEFAULT 0,
    attempt_idx CHAR(32) NOT NULL,
    responsibility VARCHAR(16) NOT NULL,
    state VARCHAR(20) NOT NULL,
    prior_usd DECIMAL(20,2) NOT NULL DEFAULT 0,
    limit_usd DECIMAL(20,2) NOT NULL DEFAULT 0,
    accepted_at DATETIME(6) NULL,
    quote_json TEXT NULL,
    user_id BIGINT NULL,
    wallet_signature VARCHAR(132) NOT NULL DEFAULT '',
    hold_id BIGINT NULL,
    tx_signature VARCHAR(88) NULL,
    network VARCHAR(32) NOT NULL DEFAULT 'solana-devnet',
    base_wire TEXT NULL,
    actual_fee_wei VARCHAR(78) NULL,
    ton_order_signature CHAR(128) NULL,
    ton_auth_hash CHAR(64) NULL,
    ton_platform_signature CHAR(128) NULL,
    ton_receive_hash CHAR(64) NULL,
    ton_fee_nano BIGINT NULL,
    ton_storage_nano BIGINT NULL,
    ton_sender_paid_nano BIGINT NULL,
    final_slot BIGINT NULL,
    second_event_id BIGINT NULL,
    fee_bearer VARCHAR(16) NOT NULL DEFAULT '',
    charged_usd DECIMAL(20,2) NOT NULL DEFAULT 0,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uk_shortfall_sequence (request_id,previous_id),
    UNIQUE KEY uk_shortfall_attempt (attempt_idx),
    UNIQUE KEY uk_shortfall_ton_auth (ton_auth_hash),
    UNIQUE KEY uk_shortfall_ton_receive (ton_receive_hash),
    UNIQUE KEY uk_shortfall_tx (tx_signature),
    UNIQUE KEY uk_shortfall_second (second_event_id),
    KEY idx_shortfall_daily (user_id,accepted_at),
    KEY idx_shortfall_latest (request_id,id),
    KEY idx_shortfall_first (first_event_id,id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;
