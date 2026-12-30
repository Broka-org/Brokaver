-- Preserve historical application data. Retire executable integrations on upgrade.
DELETE FROM addons WHERE id IN ('bridge','integrations','telegram','comments','related');
DELETE FROM package_engine WHERE version<16;
UPDATE integrations SET enabled=false;
UPDATE config SET extensions=ARRAY(SELECT id FROM addons ORDER BY id),bundle_epoch=bundle_epoch+1,sso_enabled=false,blog_enabled=false;
DELETE FROM sessions WHERE sso_from IS NOT NULL;
ALTER TABLE addons ADD COLUMN disabled boolean NOT NULL DEFAULT false;
ALTER TABLE package_engine ADD COLUMN sleeping boolean NOT NULL DEFAULT false;
ALTER TABLE config ADD COLUMN primary_admin bigint REFERENCES users;
UPDATE config SET primary_admin=(SELECT min(id) FROM users WHERE role='admin' AND NOT banned);
CREATE FUNCTION protect_primary() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='INSERT' AND NEW.role='admin' THEN
   UPDATE config SET primary_admin=NEW.id WHERE primary_admin IS NULL;
 ELSIF TG_OP='UPDATE' AND (NEW.role<>'admin' OR NEW.banned) AND EXISTS(SELECT FROM config WHERE primary_admin=NEW.id) THEN
   RAISE EXCEPTION 'primary administrator protected' USING ERRCODE='42501';
 END IF;
 IF NEW.role='admin' THEN DELETE FROM relations WHERE other=NEW.id AND kind IN ('block','ignore'); END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER primary_admin_guard AFTER INSERT OR UPDATE OF role,banned ON users FOR EACH ROW EXECUTE FUNCTION protect_primary();
ALTER TABLE relations DROP CONSTRAINT relations_kind_check, ADD CHECK(kind IN ('follow','ignore','block'));
ALTER TABLE users ADD COLUMN wall_policy text NOT NULL DEFAULT 'everyone' CHECK(wall_policy IN ('everyone','followers','closed'));
ALTER TABLE attributes ADD COLUMN required boolean NOT NULL DEFAULT false,ADD COLUMN revision int NOT NULL DEFAULT 1,ADD COLUMN public boolean NOT NULL DEFAULT true,ADD COLUMN format text NOT NULL DEFAULT 'text';
ALTER TABLE attributes_public ADD COLUMN revision int NOT NULL DEFAULT 1;
ALTER TABLE sessions ADD COLUMN ip inet, ADD COLUMN seen timestamptz NOT NULL DEFAULT now();
CREATE INDEX active_ips ON sessions(ip,seen DESC) WHERE ip IS NOT NULL;
CREATE TABLE staff_rights(uid bigint REFERENCES users, permission text NOT NULL, scope bigint NOT NULL DEFAULT 0, PRIMARY KEY(uid,permission,scope));
CREATE TABLE sanctions(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, actor bigint NOT NULL REFERENCES users, kind text NOT NULL CHECK(kind IN ('suspend','mute','review','kick','network')),target bigint REFERENCES users, tid bigint REFERENCES topics, network cidr,reason text NOT NULL,issued timestamptz NOT NULL DEFAULT now(), expires timestamptz, revoked timestamptz, revoker bigint REFERENCES users);
CREATE INDEX active_sanctions ON sanctions(target,kind) WHERE revoked IS NULL;
CREATE INDEX blocked_networks ON sanctions USING gist(network inet_ops) WHERE revoked IS NULL AND network IS NOT NULL;
ALTER TABLE reports ADD COLUMN assignee bigint REFERENCES users, ADD COLUMN priority int NOT NULL DEFAULT 1, ADD COLUMN revision bigint NOT NULL DEFAULT 1;
CREATE INDEX pending_reports ON reports(priority DESC,id DESC) WHERE NOT closed;
CREATE TABLE cases(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,uid bigint NOT NULL REFERENCES users,title text NOT NULL,assignee bigint REFERENCES users,closed boolean NOT NULL DEFAULT false,updated timestamptz NOT NULL DEFAULT now());
CREATE TABLE case_notes(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, ticket bigint REFERENCES cases,report bigint REFERENCES reports,uid bigint NOT NULL REFERENCES users,body text NOT NULL,created timestamptz NOT NULL DEFAULT now(),CHECK((ticket IS NULL)<>(report IS NULL)));
CREATE INDEX case_details ON case_notes(ticket,id);
CREATE INDEX report_details ON case_notes(report,id);
CREATE TABLE asset_rules(kind text NOT NULL, subject text NOT NULL, mb int NOT NULL CHECK(mb BETWEEN 0 AND 128), quota int NOT NULL CHECK(quota BETWEEN 0 AND 1048576), allowlist text NOT NULL, denylist text NOT NULL,PRIMARY KEY(kind,subject));
CREATE TABLE assets(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,uid bigint NOT NULL REFERENCES users, filename text NOT NULL,mime text NOT NULL, bytes bigint NOT NULL, content bytea, object_key text, created timestamptz NOT NULL DEFAULT now(), hidden boolean NOT NULL DEFAULT false, CHECK((content IS NULL)<>(object_key IS NULL)));
CREATE INDEX assets_owner ON assets(uid,id DESC);
CREATE TABLE topic_options(tid bigint PRIMARY KEY REFERENCES topics, anonymous boolean NOT NULL DEFAULT false, voice boolean NOT NULL DEFAULT false, video boolean NOT NULL DEFAULT false);
CREATE TABLE social(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,uid bigint NOT NULL REFERENCES users,wall bigint NOT NULL REFERENCES users,body text NOT NULL,asset bigint REFERENCES assets ON DELETE SET NULL,tid bigint REFERENCES topics,pid bigint REFERENCES posts,shared bigint REFERENCES social,story boolean NOT NULL DEFAULT false, audience text NOT NULL CHECK(audience IN ('public','followers','private')),except_ids bigint[] NOT NULL DEFAULT '{}', archive boolean NOT NULL DEFAULT false, comments boolean NOT NULL DEFAULT true, created timestamptz NOT NULL DEFAULT now(), edited timestamptz, removed boolean NOT NULL DEFAULT false);
CREATE INDEX wall_posts ON social(wall,id DESC) WHERE NOT removed;
CREATE INDEX social_feed ON social(story,created DESC,id DESC) WHERE NOT removed;
CREATE INDEX attached_asset ON social(asset) WHERE asset IS NOT NULL;
CREATE TABLE social_comments(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,entry bigint NOT NULL REFERENCES social,uid bigint NOT NULL REFERENCES users, body text NOT NULL, created timestamptz NOT NULL DEFAULT now());
CREATE INDEX social_discussion ON social_comments(entry,id);
CREATE TABLE social_reactions(entry bigint REFERENCES social,uid bigint REFERENCES users,emoji text NOT NULL,PRIMARY KEY(entry,uid));
CREATE TABLE topic_assets(pid bigint REFERENCES posts ON DELETE CASCADE,asset bigint UNIQUE REFERENCES assets ON DELETE CASCADE,PRIMARY KEY(pid,asset));
CREATE TABLE incognito_links(owner_id bigint PRIMARY KEY REFERENCES users,token text UNIQUE NOT NULL);
CREATE TABLE incognito_notes(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,author bigint NOT NULL REFERENCES users,recipient bigint REFERENCES users,tid bigint REFERENCES topics,body text NOT NULL,created timestamptz NOT NULL DEFAULT now(),CHECK((recipient IS NULL)<>(tid IS NULL)));
CREATE INDEX incognito_inbox ON incognito_notes(recipient,id DESC);
CREATE INDEX incognito_thread ON incognito_notes(tid,id DESC);
CREATE TABLE incognito_blocks(owner_id bigint REFERENCES users,blocked bigint REFERENCES users,PRIMARY KEY(owner_id,blocked));


CREATE FUNCTION blocked_pair(a bigint,b bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT FROM relations WHERE kind IN ('block','ignore') AND ((uid=a AND other=b) OR (uid=b AND other=a)))
$$;
CREATE FUNCTION social_visible(s social,viewer bigint,scope_ids bigint[]) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT NOT s.removed AND NOT blocked_pair(s.uid,viewer) AND NOT blocked_pair(s.wall,viewer)
 AND (s.uid=viewer OR (
   NOT viewer=ANY(s.except_ids) AND (s.audience='public' OR s.audience='followers' AND EXISTS(SELECT FROM relations WHERE uid=viewer AND other=s.uid AND kind='follow'))
   AND (NOT s.story OR s.created>now()-interval '24 hours' OR s.archive)))
 AND NOT EXISTS(SELECT FROM users WHERE id IN (s.wall,s.uid) AND (banned OR (id<>viewer AND (NOT listed OR private_profile OR profile_members AND viewer=0))))
 AND (s.tid IS NULL OR EXISTS(SELECT FROM topics t WHERE t.id=s.tid AND NOT t.hidden AND t.cid=ANY(scope_ids) AND NOT blocked_pair(t.uid,viewer)))
 AND (s.pid IS NULL OR EXISTS(SELECT FROM posts p JOIN topics t ON t.id=p.tid WHERE p.id=s.pid AND NOT p.hidden AND NOT p.pending AND NOT t.hidden AND t.cid=ANY(scope_ids) AND NOT blocked_pair(p.uid,viewer)))
 AND (s.shared IS NULL OR EXISTS(SELECT FROM social origin WHERE origin.id=s.shared AND origin.shared IS NULL AND origin.id<s.id AND social_visible(origin,viewer,scope_ids)))
$$;

CREATE TABLE legacy_source(source text,kind text,old_id bigint,original jsonb NOT NULL, PRIMARY KEY(source,kind,old_id));
