-- The prior schema can only represent a split. Never drop a refund history.
ALTER TABLE chain_receipt_surplus ADD CONSTRAINT ck_only_split CHECK (return_kind='');

ALTER TABLE chain_receipt_surplus
 DROP CHECK ck_only_split,
 DROP CHECK ck_receipt_surplus_source,
 DROP FOREIGN KEY fk_receipt_surplus_event,
 DROP FOREIGN KEY fk_receipt_surplus_split,
 DROP FOREIGN KEY fk_receipt_surplus_request,
 DROP COLUMN split_event_id,
 DROP COLUMN refund_request_id,
 DROP COLUMN return_kind,
 ADD CONSTRAINT `fk_receipt_surplus_binding` FOREIGN KEY (`event_id`) REFERENCES `chain_receive_request` (`matched_event_id`);
