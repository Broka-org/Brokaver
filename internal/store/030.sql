-- An installation ID is generated locally. Never import another site's config.
CREATE TABLE site_identity (singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), site uuid NOT NULL DEFAULT gen_random_uuid());
INSERT INTO site_identity DEFAULT VALUES;
CREATE TABLE merge_runs (
 source text PRIMARY KEY, origin uuid UNIQUE NOT NULL, manifest text UNIQUE NOT NULL,
 imported bigint NOT NULL, archived bigint NOT NULL, finished timestamptz NOT NULL DEFAULT now()
);
-- Transitive provenance prevents A -> B -> C -> A and overlapping trees.
CREATE TABLE merge_origins (site uuid PRIMARY KEY, source text NOT NULL REFERENCES merge_runs);
CREATE TABLE merge_ids (
 source text REFERENCES merge_runs DEFERRABLE INITIALLY DEFERRED,
 entity text NOT NULL, original bigint NOT NULL, destination bigint NOT NULL,
 PRIMARY KEY(source,entity,original), UNIQUE(entity,destination)
);
CREATE TABLE merge_recordings (
 source text REFERENCES merge_runs DEFERRABLE INITIALLY DEFERRED,
 original uuid NOT NULL, destination uuid NOT NULL UNIQUE, PRIMARY KEY(source,original)
);
-- Relational identifiers may change. Signed bytes and key-vault AAD never do.
ALTER TABLE messenger_keys ADD COLUMN vault_uid bigint;
CREATE TABLE wire_readers (
 realm uuid NOT NULL, uid bigint REFERENCES users ON DELETE CASCADE,
 original bigint NOT NULL, PRIMARY KEY(realm,uid), UNIQUE(realm,original)
);
CREATE TABLE wire_messages (
 entity text CHECK(entity IN ('mail','room_posts','chat_lines')),
 message bigint NOT NULL, realm uuid NOT NULL, sender bigint NOT NULL,
 scope text NOT NULL, PRIMARY KEY(entity,message)
);
CREATE INDEX wire_readers_person ON wire_readers(uid);
CREATE INDEX blocked_incoming ON relations(other,uid) WHERE kind IN ('ignore','block');
CREATE INDEX blocked_outgoing ON relations(uid,other) WHERE kind IN ('ignore','block');
CREATE INDEX live_topic_scores ON posts(tid,uid,id) WHERE NOT hidden AND NOT pending;
CREATE INDEX active_social_recent ON social(id DESC) WHERE NOT removed;


-- A missing historical reader must never fall back to a coincidentally
-- matching local user ID. The current ID still owns all permission checks.
CREATE FUNCTION wire_stamp(kind text,msg bigint,viewer bigint) RETURNS jsonb LANGUAGE sql STABLE AS $$
 SELECT jsonb_build_object('sender',m.sender::text,'scope',m.scope,'reader',coalesce(r.original,0)::text)
 FROM wire_messages m LEFT JOIN wire_readers r ON r.realm=m.realm AND r.uid=viewer
 WHERE m.entity=kind AND m.message=msg
$$;
