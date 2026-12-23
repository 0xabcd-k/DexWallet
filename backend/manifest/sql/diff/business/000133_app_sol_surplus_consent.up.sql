CREATE TABLE chain_sol_surplus_consent (
    event_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    previous_id BIGINT NOT NULL,
    quote_idx CHAR(32) NOT NULL,
    sponsor VARCHAR(44) NOT NULL,
    quoted_fee BIGINT NOT NULL,
    valid_until BIGINT NOT NULL,
    wallet_signature VARCHAR(88) NOT NULL DEFAULT '',
    accepted_at DATETIME(6) NULL,
    PRIMARY KEY (event_id),
    UNIQUE KEY uk_sol_surplus_quote (quote_idx),
    KEY idx_sol_surplus_consent_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

ALTER TABLE chain_sol_surplus_consent
 ADD CONSTRAINT fk_sol_consent_case FOREIGN KEY (event_id) REFERENCES chain_sol_surplus_return (event_id),
 ADD CONSTRAINT fk_sol_consent_user FOREIGN KEY (user_id) REFERENCES `user` (id),
 ADD CONSTRAINT ck_sol_surplus_consent CHECK (
    previous_id>=0 AND quoted_fee>0 AND valid_until>0 AND sponsor<>'' AND CHAR_LENGTH(quote_idx)=32
    AND (wallet_signature='')=(accepted_at IS NULL));
