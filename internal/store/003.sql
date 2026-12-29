CREATE TABLE resets(uid bigint PRIMARY KEY REFERENCES users, token bytea UNIQUE NOT NULL, expires timestamptz NOT NULL);
CREATE INDEX resets_exp ON resets(expires);
