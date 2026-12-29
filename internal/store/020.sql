ALTER TABLE users ADD COLUMN quiet_reading boolean NOT NULL DEFAULT false;
ALTER TABLE addons ADD COLUMN receipt bytea;
