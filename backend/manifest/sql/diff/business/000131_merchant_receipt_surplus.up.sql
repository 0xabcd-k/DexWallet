CREATE TABLE `chain_receipt_surplus` (
    `event_id` BIGINT NOT NULL,
    `excess_atoms` VARCHAR(78) NOT NULL,
    `created_at` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (`event_id`)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin;

ALTER TABLE `chain_receipt_surplus`
 ADD CONSTRAINT `fk_receipt_surplus_binding` FOREIGN KEY (`event_id`) REFERENCES `chain_receive_request` (`matched_event_id`),
 ADD CONSTRAINT `ck_receipt_surplus_positive` CHECK (`excess_atoms` REGEXP '^[1-9][0-9]{0,77}$');
