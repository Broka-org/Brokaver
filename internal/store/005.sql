ALTER TABLE config ADD COLUMN revision bigint NOT NULL DEFAULT 1,
 ADD COLUMN review_mode text NOT NULL DEFAULT 'off' CHECK(review_mode IN ('off','first','all')),
 ADD COLUMN blocked_words text NOT NULL DEFAULT '', ADD COLUMN accent text NOT NULL DEFAULT 'purple',
 ADD COLUMN sponsor text NOT NULL DEFAULT '', ADD COLUMN sponsor_url text NOT NULL DEFAULT '',
 ADD COLUMN require_email bool NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN signature text NOT NULL DEFAULT '', ADD COLUMN website text NOT NULL DEFAULT '',
 ADD COLUMN allow_dm bool NOT NULL DEFAULT true, ADD COLUMN muted_until timestamptz, ADD COLUMN verified bool NOT NULL DEFAULT false,
 ADD COLUMN auto_watch bool NOT NULL DEFAULT true, ADD COLUMN mention_alerts bool NOT NULL DEFAULT true;
ALTER TABLE sessions ADD COLUMN id bigint GENERATED ALWAYS AS IDENTITY UNIQUE, ADD COLUMN agent text NOT NULL DEFAULT '',
 ADD COLUMN started timestamptz NOT NULL DEFAULT now();
CREATE TABLE factors(uid bigint PRIMARY KEY REFERENCES users, secret bytea NOT NULL, enabled bool DEFAULT false NOT NULL, last_step bigint NOT NULL DEFAULT -1, issued timestamptz NOT NULL DEFAULT now());
CREATE TABLE recovery_codes(uid bigint REFERENCES users, token bytea NOT NULL,PRIMARY KEY(uid,token));
CREATE TABLE email_checks(uid bigint PRIMARY KEY REFERENCES users, token bytea UNIQUE NOT NULL, expires timestamptz NOT NULL);
CREATE TABLE identities(issuer text,subject text,uid bigint REFERENCES users NOT NULL,PRIMARY KEY(issuer,subject),UNIQUE(issuer,uid));
CREATE TABLE signin_states(state bytea PRIMARY KEY, binding bytea NOT NULL, verifier text NOT NULL,nonce text NOT NULL,uid bigint REFERENCES users, expires timestamptz NOT NULL);
CREATE TABLE security_events(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,uid bigint NOT NULL REFERENCES users,kind text NOT NULL, at timestamptz DEFAULT now(),agent text NOT NULL);
CREATE INDEX security_history ON security_events(uid,id DESC);

CREATE TABLE teams(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,name text UNIQUE NOT NULL,price text NOT NULL DEFAULT '',days int NOT NULL DEFAULT 30 CHECK(days BETWEEN 1 AND 3650));
CREATE TABLE memberships(uid bigint REFERENCES users,team bigint REFERENCES teams,expires timestamptz,PRIMARY KEY(uid,team));
CREATE TABLE purchases(ref text PRIMARY KEY,uid bigint NOT NULL REFERENCES users,team bigint NOT NULL REFERENCES teams,days int NOT NULL, paid timestamptz,session text UNIQUE);
ALTER TABLE categories ADD COLUMN parent bigint REFERENCES categories, ADD COLUMN readers bigint REFERENCES teams, ADD COLUMN writers bigint REFERENCES teams;
CREATE INDEX subforum ON categories(parent);
CREATE FUNCTION category_scope(viewer bigint,lvl int) RETURNS TABLE(cid bigint, writable bool, public bool, depth int, ordering bigint[])
LANGUAGE SQL STABLE AS $$
 WITH RECURSIVE groups AS (SELECT team FROM memberships WHERE uid=viewer AND (expires IS NULL OR expires>now())),
 permitted AS (
 SELECT id,parent,position,
 (lvl=2 OR (NOT archived AND (writers IS NULL OR writers IN(SELECT team FROM groups)))) AS can_write,
 (access=0 AND readers IS NULL) AS pub
 FROM categories WHERE lvl=2 OR (access<=lvl AND (readers IS NULL OR readers IN (SELECT team FROM groups)))),
 tree AS (
 SELECT id,can_write,pub,0 AS n,ARRAY[position::bigint,id] AS sort FROM permitted WHERE parent IS NULL
 UNION ALL
 SELECT p.id,t.can_write AND p.can_write,t.pub AND p.pub,t.n+1,t.sort||ARRAY[p.position::bigint,p.id]
 FROM permitted p JOIN tree t ON p.parent=t.id)
 SELECT * FROM tree
$$;
CREATE VIEW public_categories AS SELECT cid AS id FROM category_scope(0,0);
CREATE TABLE warnings(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,uid bigint NOT NULL REFERENCES users,actor bigint NOT NULL REFERENCES users,reason text NOT NULL,points int NOT NULL,at timestamptz DEFAULT now());
CREATE INDEX warnings_uid ON warnings(uid,id DESC);
CREATE TABLE category_watches(uid bigint REFERENCES users,cid bigint REFERENCES categories,PRIMARY KEY(uid,cid));
CREATE INDEX fanout_category ON category_watches(cid,uid);
CREATE TABLE relations(uid bigint REFERENCES users,other bigint REFERENCES users,kind text NOT NULL CHECK(kind IN ('follow','ignore')), PRIMARY KEY(uid,other), CHECK(uid<>other));
ALTER TABLE topics ADD COLUMN kind text NOT NULL DEFAULT 'discussion' CHECK(kind IN ('discussion','question','suggestion','article')),
 ADD COLUMN prefix text NOT NULL DEFAULT '', ADD COLUMN featured bool NOT NULL DEFAULT false,
 ADD COLUMN closes timestamptz, ADD COLUMN score int NOT NULL DEFAULT 0;
CREATE INDEX topic_kind ON topics(kind,active DESC) WHERE NOT hidden;
CREATE INDEX featured ON topics(active DESC) WHERE featured AND NOT hidden;
CREATE INDEX suggestions ON topics(score DESC,id DESC) WHERE kind='suggestion' AND NOT hidden;
ALTER TABLE likes ADD COLUMN reaction text NOT NULL DEFAULT 'like';
ALTER TABLE posts ADD COLUMN score int NOT NULL DEFAULT 0, ADD COLUMN pending bool NOT NULL DEFAULT false;
CREATE INDEX approvals ON posts(id) WHERE pending;
CREATE TABLE ratings(pid bigint REFERENCES posts,uid bigint REFERENCES users,weight int NOT NULL CHECK(weight IN (-1,1)),PRIMARY KEY(pid,uid));
CREATE TABLE rooms(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,subject text NOT NULL,owner bigint NOT NULL REFERENCES users,updated timestamptz DEFAULT now());
CREATE TABLE participants(room bigint REFERENCES rooms, uid bigint REFERENCES users, starred bool DEFAULT false NOT NULL, joined timestamptz DEFAULT now(), PRIMARY KEY(room,uid));
CREATE INDEX room_by_member ON participants(uid,room);
CREATE TABLE room_posts(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, room bigint NOT NULL REFERENCES rooms,uid bigint NOT NULL REFERENCES users,body text NOT NULL,at timestamptz NOT NULL DEFAULT now());
CREATE INDEX room_history ON room_posts(room,id DESC);
-- Permission and moderation changes invalidate all processes' anonymous summaries.
CREATE FUNCTION change_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN UPDATE config SET revision=revision+1; RETURN NULL; END $$;
CREATE TRIGGER category_revision AFTER INSERT OR UPDATE OR DELETE ON categories FOR EACH STATEMENT EXECUTE FUNCTION change_revision();
CREATE TRIGGER topic_revision AFTER UPDATE OF hidden,title,cid ON topics FOR EACH STATEMENT EXECUTE FUNCTION change_revision();
CREATE TRIGGER user_revision AFTER UPDATE OF banned,listed,name,avatar ON users FOR EACH STATEMENT EXECUTE FUNCTION change_revision();
