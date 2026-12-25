ALTER TABLE chain_receipt_surplus
 DROP CHECK ck_receipt_surplus_source,
 ADD CONSTRAINT ck_receipt_surplus_source CHECK (
   (return_kind='' AND split_event_id IS NOT NULL AND split_event_id=event_id AND refund_request_id IS NULL)
   OR (return_kind IN ('duplicate','late','underpaid') AND split_event_id IS NULL AND refund_request_id IS NOT NULL));
