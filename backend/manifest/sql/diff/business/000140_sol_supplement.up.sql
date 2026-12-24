CREATE TABLE chain_sol_supplement (
    request_id BIGINT NOT NULL,
    first_event_id BIGINT NOT NULL,
    second_event_id BIGINT NOT NULL,
    first_revision BIGINT NOT NULL,
    second_revision BIGINT NOT NULL,
    proposal_idx CHAR(32) NOT NULL,
    user_id BIGINT NULL,
    wallet_signature VARCHAR(88) NOT NULL DEFAULT '',
    signed_until BIGINT NOT NULL DEFAULT 0,
    confirmed_at DATETIME(6) NULL,
    PRIMARY KEY (request_id),
    UNIQUE KEY uk_sol_supplement_first (first_event_id),
    UNIQUE KEY uk_sol_supplement_second (second_event_id),
    UNIQUE KEY uk_sol_supplement_proposal (proposal_idx),
    KEY idx_sol_supplement_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

ALTER TABLE chain_sol_supplement
 ADD CONSTRAINT fk_sol_supplement_request FOREIGN KEY (request_id) REFERENCES chain_receive_request (id),
 ADD CONSTRAINT fk_sol_supplement_first FOREIGN KEY (first_event_id) REFERENCES chain_transfer_event (id),
 ADD CONSTRAINT fk_sol_supplement_second FOREIGN KEY (second_event_id) REFERENCES chain_transfer_event (id),
 ADD CONSTRAINT fk_sol_supplement_user FOREIGN KEY (user_id) REFERENCES `user` (id),
 ADD CONSTRAINT ck_sol_supplement_terms CHECK (first_event_id<>second_event_id AND first_revision>=0 AND second_revision>=0 AND CHAR_LENGTH(proposal_idx)=32),
 ADD CONSTRAINT ck_sol_supplement_confirmation CHECK (
    (confirmed_at IS NULL AND user_id IS NULL AND wallet_signature='' AND signed_until=0) OR
    (confirmed_at IS NOT NULL AND user_id IS NOT NULL AND wallet_signature<>'' AND signed_until>0));
