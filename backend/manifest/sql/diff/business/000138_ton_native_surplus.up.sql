CREATE TABLE chain_ton_surplus_return (
    event_id BIGINT NOT NULL,
    responsibility VARCHAR(12) NOT NULL,
    state VARCHAR(16) NOT NULL,
    pending_nano BIGINT NOT NULL,
    charged_nano BIGINT NOT NULL DEFAULT 0,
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
    gross_nano BIGINT NOT NULL,
    prior_nano BIGINT NOT NULL,
    budget_nano BIGINT NOT NULL,
    estimated_gain_nano BIGINT NOT NULL,
    valid_until BIGINT NOT NULL,
    wallet_signature VARCHAR(128) NOT NULL DEFAULT '',
    intent_id BIGINT NULL,
    actual_nano BIGINT NULL,
    storage_nano BIGINT NOT NULL DEFAULT 0,
    gain_nano BIGINT NOT NULL DEFAULT 0,
    failure_json JSON NULL,
    platform_shortfall BOOLEAN NOT NULL DEFAULT FALSE,
    fee_bearer VARCHAR(12) NOT NULL DEFAULT '',
    PRIMARY KEY (id),
    UNIQUE KEY uk_ton_surplus_quote (quote_idx),
    UNIQUE KEY uk_ton_surplus_predecessor (event_id,previous_id),
    UNIQUE KEY uk_ton_surplus_intent (intent_id),
    KEY idx_ton_surplus_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

ALTER TABLE chain_ton_surplus_return
 ADD CONSTRAINT fk_ton_surplus_event FOREIGN KEY (event_id) REFERENCES chain_receipt_surplus (event_id),
 ADD CONSTRAINT fk_ton_surplus_current FOREIGN KEY (intent_id) REFERENCES chain_send_intent (id),
 ADD CONSTRAINT ck_ton_surplus_return CHECK (
    responsibility IN ('payer','platform') AND state IN ('ready','paying','fee_review','returned','residual')
    AND (state='ready' OR intent_id IS NOT NULL)
    AND pending_nano>=0 AND charged_nano>=0 AND (state='returned')=(pending_nano=0));

ALTER TABLE chain_ton_surplus_attempt
 ADD CONSTRAINT fk_ton_surplus_case FOREIGN KEY (event_id) REFERENCES chain_ton_surplus_return (event_id),
 ADD CONSTRAINT fk_ton_surplus_intent FOREIGN KEY (intent_id) REFERENCES chain_send_intent (id),
 ADD CONSTRAINT fk_ton_surplus_user FOREIGN KEY (user_id) REFERENCES `user` (id),
 ADD CONSTRAINT ck_ton_surplus_attempt CHECK (
    previous_id>=0 AND valid_until>0 AND CHAR_LENGTH(quote_idx)=32 AND CHAR_LENGTH(sponsor)=66 AND CHAR_LENGTH(public_key)=64
    AND gross_nano>0 AND prior_nano>=0 AND budget_nano>0 AND estimated_gain_nano>0 AND estimated_gain_nano<=gross_nano
    AND (intent_id IS NULL OR CHAR_LENGTH(wallet_signature)=128)
    AND (actual_nano IS NULL OR (intent_id IS NOT NULL AND actual_nano>=0))
    AND storage_nano>=0 AND gain_nano>=0 AND fee_bearer IN ('','payer','platform')
    AND (actual_nano IS NOT NULL OR (failure_json IS NULL AND fee_bearer='' AND gain_nano=0))
    AND (failure_json IS NULL OR gain_nano=0));
