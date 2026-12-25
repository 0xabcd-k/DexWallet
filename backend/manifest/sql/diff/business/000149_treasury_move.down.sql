-- Do not discard decisions or their audit targets.
ALTER TABLE `treasury_move` ADD CONSTRAINT `ck_move_empty` CHECK (`applicant_id`=0);
DROP TABLE `treasury_move`;
