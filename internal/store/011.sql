ALTER TABLE users ADD COLUMN private_profile boolean NOT NULL DEFAULT false;
CREATE TRIGGER privacy_revision AFTER UPDATE OF private_profile ON users FOR EACH STATEMENT EXECUTE FUNCTION change_revision();
CREATE TABLE collections(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 uid bigint NOT NULL REFERENCES users, title text NOT NULL,
 query text NOT NULL, shared boolean NOT NULL DEFAULT false,
 UNIQUE(uid,title)
);
CREATE INDEX shared_collections ON collections(id) WHERE shared;
CREATE TABLE spam_batches(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 actor bigint NOT NULL REFERENCES users, target bigint NOT NULL REFERENCES users,
 created timestamptz NOT NULL DEFAULT now(), undone timestamptz,
 topics bigint[] NOT NULL,replies bigint[] NOT NULL,solutions bigint[] NOT NULL
);
CREATE INDEX recent_author ON posts(uid,created DESC) WHERE NOT hidden;
CREATE TABLE digest_preferences(
 uid bigint PRIMARY KEY REFERENCES users, english boolean NOT NULL,
 due timestamptz NOT NULL DEFAULT now()+interval '7 days',
 failures int NOT NULL DEFAULT 0
);
CREATE INDEX digest_schedule ON digest_preferences(due);
