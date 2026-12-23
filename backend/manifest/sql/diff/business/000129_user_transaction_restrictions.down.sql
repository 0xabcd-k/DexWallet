-- Never silently restore blocked transactions or reset a revision used for review.
ALTER TABLE `user` ADD CONSTRAINT ck_restriction_rollback
    CHECK (transaction_restrictions = 0 AND restriction_revision = 0);
ALTER TABLE `user` DROP CHECK ck_restriction_rollback,
    DROP COLUMN restriction_revision, DROP COLUMN transaction_restrictions;
