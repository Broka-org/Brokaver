ALTER TABLE config
 ADD COLUMN sso_enabled boolean NOT NULL DEFAULT false,
 ADD COLUMN sso_peer text NOT NULL DEFAULT '',
 ADD COLUMN sso_reverse boolean NOT NULL DEFAULT false,
 ADD COLUMN sso_profiles boolean NOT NULL DEFAULT true;
ALTER TABLE users
 ADD COLUMN sso_sub text,
 ADD COLUMN sso_grant text NOT NULL DEFAULT '',
 ADD COLUMN sso_peer text NOT NULL DEFAULT '',
 ADD COLUMN sso_sync boolean NOT NULL DEFAULT true;
CREATE UNIQUE INDEX forum_sso_subject ON users(sso_sub) WHERE sso_sub IS NOT NULL;
ALTER TABLE sessions
 ADD COLUMN sso_sid uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
 ADD COLUMN sso_from uuid,
 ADD COLUMN sso_checked timestamptz NOT NULL DEFAULT now();
CREATE INDEX forum_sso_source ON sessions(sso_from) WHERE sso_from IS NOT NULL;
CREATE TABLE forum_sso_flows(
 state bytea PRIMARY KEY, challenge text NOT NULL, uid bigint REFERENCES users ON DELETE CASCADE,
 local_token bytea REFERENCES sessions(token) ON DELETE CASCADE,
 expires timestamptz NOT NULL DEFAULT now()+interval '5 minutes'
);
CREATE INDEX forum_sso_flow_ttl ON forum_sso_flows(expires);
CREATE TABLE forum_sso_codes(
 code bytea PRIMARY KEY, state bytea NOT NULL UNIQUE, challenge text NOT NULL,
 sid uuid NOT NULL REFERENCES sessions(sso_sid) ON DELETE CASCADE,
 expires timestamptz NOT NULL DEFAULT now()+interval '60 seconds'
);
CREATE INDEX forum_sso_code_ttl ON forum_sso_codes(expires);

ALTER TABLE config ADD COLUMN sso_verified boolean NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN sso_reverse boolean NOT NULL DEFAULT false;
ALTER TABLE challenges ADD COLUMN sso_from uuid, ADD COLUMN sso_grant text;
