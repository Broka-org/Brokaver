CREATE TABLE challenges(token bytea PRIMARY KEY,uid bigint NOT NULL REFERENCES users,expires timestamptz NOT NULL);
CREATE INDEX challenges_uid ON challenges(uid);
CREATE INDEX signin_states_expire ON signin_states(expires);
CREATE INDEX challenges_expire ON challenges(expires);
