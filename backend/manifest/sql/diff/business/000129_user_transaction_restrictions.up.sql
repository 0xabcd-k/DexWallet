ALTER TABLE `user`
    ADD COLUMN `transaction_restrictions` INT NOT NULL DEFAULT 0 AFTER `payment_restricted_until`,
    ADD COLUMN `restriction_revision` BIGINT NOT NULL DEFAULT 0 AFTER `transaction_restrictions`;
