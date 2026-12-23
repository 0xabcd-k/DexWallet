CREATE TABLE chain_base_surplus_return (
    event_id BIGINT NOT NULL,
    responsibility VARCHAR(12) NOT NULL,
    state VARCHAR(16) NOT NULL,
    pending_wei VARCHAR(78) NOT NULL,
    charged_wei VARCHAR(78) NOT NULL DEFAULT '0',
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
    gross_wei VARCHAR(78) NOT NULL,
    prior_wei VARCHAR(78) NOT NULL,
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

ALTER TABLE chain_base_surplus_return
 ADD CONSTRAINT fk_base_surplus_event FOREIGN KEY (event_id) REFERENCES chain_receipt_surplus (event_id),
 ADD CONSTRAINT fk_base_surplus_current FOREIGN KEY (payout_id) REFERENCES base_payout (id),
 ADD CONSTRAINT ck_base_surplus_return CHECK (
    responsibility IN ('payer','platform') AND state IN ('ready','paying','fee_review','returned','residual')
    AND (state='ready' OR payout_id IS NOT NULL)
    AND pending_wei REGEXP '^(0|[1-9][0-9]{0,77})$' AND charged_wei REGEXP '^(0|[1-9][0-9]{0,77})$'
    AND (state='returned')=(pending_wei='0'));

ALTER TABLE chain_base_surplus_attempt
 ADD CONSTRAINT fk_base_surplus_case FOREIGN KEY (event_id) REFERENCES chain_base_surplus_return (event_id),
 ADD CONSTRAINT fk_base_surplus_payout FOREIGN KEY (payout_id) REFERENCES base_payout (id),
 ADD CONSTRAINT fk_base_surplus_user FOREIGN KEY (user_id) REFERENCES `user` (id),
 ADD CONSTRAINT ck_base_surplus_attempt CHECK (
    previous_id>=0 AND valid_until>0 AND CHAR_LENGTH(quote_idx)=32 AND CHAR_LENGTH(sponsor)=42
    AND gross_wei REGEXP '^[1-9][0-9]{0,77}$' AND prior_wei REGEXP '^(0|[1-9][0-9]{0,77})$'
    AND budget_wei REGEXP '^[1-9][0-9]{0,77}$' AND (actual_wei IS NULL OR actual_wei REGEXP '^(0|[1-9][0-9]{0,77})$')
    AND (payout_id IS NULL OR CHAR_LENGTH(wallet_signature)=132)
    AND (actual_wei IS NULL OR payout_id IS NOT NULL) AND fee_bearer IN ('','payer','platform')
    AND (actual_wei IS NOT NULL OR (failure_json IS NULL AND fee_bearer='')));
