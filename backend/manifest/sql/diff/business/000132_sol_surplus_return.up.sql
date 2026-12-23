CREATE TABLE chain_sol_surplus_return (
    event_id BIGINT NOT NULL,
    responsibility VARCHAR(12) NOT NULL,
    state VARCHAR(16) NOT NULL,
    pending_atoms VARCHAR(20) NOT NULL,
    charged_lamports BIGINT NOT NULL DEFAULT 0,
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

ALTER TABLE chain_sol_surplus_return
 ADD CONSTRAINT fk_sol_surplus_event FOREIGN KEY (event_id) REFERENCES chain_receipt_surplus (event_id),
 ADD CONSTRAINT fk_sol_surplus_current FOREIGN KEY (payout_id) REFERENCES solana_payout (id),
 ADD CONSTRAINT ck_sol_surplus_case CHECK (
    responsibility IN ('payer','platform') AND charged_lamports>=0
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
