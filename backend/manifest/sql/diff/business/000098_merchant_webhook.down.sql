ALTER TABLE merchant_webhook ADD CONSTRAINT ck_webhook_rollback CHECK (version=0);
DROP TABLE merchant_delivery_attempt;
DROP TABLE merchant_delivery;
DROP TABLE merchant_webhook;
