
ALTER TABLE config ADD COLUMN extensions text[] NOT NULL DEFAULT '{}',
 ADD COLUMN remote_media boolean NOT NULL DEFAULT false, ADD COLUMN storage text NOT NULL DEFAULT 'local',
 ADD COLUMN media_mb int NOT NULL DEFAULT 12 CHECK(media_mb BETWEEN 1 AND 32),
 ADD COLUMN library_members boolean NOT NULL DEFAULT false,
 ADD COLUMN catalog_version bigint NOT NULL DEFAULT 0,
 ADD COLUMN interface_labels jsonb NOT NULL DEFAULT '{}';
CREATE TABLE addons(id text PRIMARY KEY, version bigint NOT NULL, digest text NOT NULL, payload bytea NOT NULL);
CREATE TABLE recordings(
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), owner bigint NOT NULL REFERENCES users,
 title text NOT NULL, mime text NOT NULL, src text NOT NULL DEFAULT '', backend text NOT NULL,
 content bytea, bytes bigint NOT NULL, audience text NOT NULL CHECK(audience IN ('private','members','public')),
 profile boolean NOT NULL DEFAULT false, created timestamptz NOT NULL DEFAULT now());
CREATE INDEX ON recordings(owner,created DESC);
CREATE UNIQUE INDEX ON recordings(owner) WHERE profile;

ALTER TABLE users ADD COLUMN directory boolean NOT NULL DEFAULT true, ADD COLUMN activity_visible boolean NOT NULL DEFAULT true, ADD COLUMN contacts_only boolean NOT NULL DEFAULT false, ADD COLUMN allow_invite boolean NOT NULL DEFAULT true, ADD COLUMN photo_members boolean NOT NULL DEFAULT false, ADD COLUMN profile_members boolean NOT NULL DEFAULT false;
ALTER TABLE config ADD COLUMN directory_members boolean NOT NULL DEFAULT false;
CREATE INDEX ON posts(created DESC) WHERE NOT hidden;
CREATE INDEX ON users(joined DESC);
CREATE INDEX ON topics(created DESC) WHERE NOT hidden;
CREATE INDEX ON reports(at DESC) WHERE NOT closed;
CREATE TRIGGER directory_revision AFTER UPDATE OF directory,profile_members ON users FOR EACH STATEMENT EXECUTE FUNCTION change_revision();
