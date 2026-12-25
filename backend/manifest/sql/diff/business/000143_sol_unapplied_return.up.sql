-- A full refund references the original request without making it paid.
ALTER TABLE chain_receipt_surplus
 ADD COLUMN split_event_id BIGINT NULL AFTER excess_atoms,
 ADD COLUMN refund_request_id BIGINT NULL AFTER split_event_id,
 ADD COLUMN return_kind VARCHAR(12) NOT NULL DEFAULT '' AFTER refund_request_id;

UPDATE chain_receipt_surplus SET split_event_id=event_id;

ALTER TABLE chain_receipt_surplus
 DROP FOREIGN KEY fk_receipt_surplus_binding,
 ADD CONSTRAINT fk_receipt_surplus_event FOREIGN KEY (event_id) REFERENCES chain_transfer_event (id),
 ADD CONSTRAINT fk_receipt_surplus_split FOREIGN KEY (split_event_id) REFERENCES chain_receive_request (matched_event_id),
 ADD CONSTRAINT fk_receipt_surplus_request FOREIGN KEY (refund_request_id) REFERENCES chain_receive_request (id),
 ADD CONSTRAINT ck_receipt_surplus_source CHECK (
   (return_kind='' AND split_event_id IS NOT NULL AND split_event_id=event_id AND refund_request_id IS NULL)
   OR (return_kind IN ('duplicate','late') AND split_event_id IS NULL AND refund_request_id IS NOT NULL));
