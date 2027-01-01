CREATE TABLE `support_reply_cursor` (
    `id` BIGINT NOT NULL AUTO_INCREMENT,
    `project_idx` VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `user_id` BIGINT NOT NULL,
    `latest_reply_idx` BIGINT NOT NULL,
    PRIMARY KEY (`id`),
    UNIQUE KEY `uk_support_project_user` (`project_idx`, `user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

ALTER TABLE `support_reply_cursor`
    ADD CONSTRAINT `fk_support_reply_user` FOREIGN KEY (`user_id`) REFERENCES `user` (`id`),
    ADD CONSTRAINT `ck_support_reply_idx` CHECK (`latest_reply_idx` > 0);
