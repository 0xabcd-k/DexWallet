ALTER TABLE `email_identity` ADD CONSTRAINT `fk_email_user`
    FOREIGN KEY (`user_id`) REFERENCES `user` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT;
ALTER TABLE `telegram_identity` ADD CONSTRAINT `fk_telegram_user`
    FOREIGN KEY (`user_id`) REFERENCES `user` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT;
ALTER TABLE `support_reply_cursor`
    ADD CONSTRAINT `fk_support_reply_user` FOREIGN KEY (`user_id`) REFERENCES `user` (`id`),
    ADD CONSTRAINT `ck_support_reply_idx` CHECK (`latest_reply_idx` > 0);
