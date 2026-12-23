-- A pending liability must not turn into a fully attributed receipt.
ALTER TABLE `chain_receipt_surplus` ADD CONSTRAINT `ck_no_receipt_surplus` CHECK (`event_id` IS NULL);
DROP TABLE `chain_receipt_surplus`;
