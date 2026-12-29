CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE TABLE config(singleton bool PRIMARY KEY DEFAULT true CHECK(singleton), signup bool NOT NULL DEFAULT true, readonly bool NOT NULL DEFAULT false, notice text NOT NULL DEFAULT '');
INSERT INTO config DEFAULT VALUES;
CREATE TABLE users(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 name text NOT NULL, email text, pass text, role text NOT NULL DEFAULT 'member' CHECK(role IN ('member','mod','admin','bot')),
 banned bool NOT NULL DEFAULT false, bio text NOT NULL DEFAULT '', avatar int NOT NULL DEFAULT 0,
 joined timestamptz NOT NULL DEFAULT now(), seen timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_name ON users(lower(name));
CREATE UNIQUE INDEX users_email ON users(lower(email));
CREATE TABLE sessions(token bytea PRIMARY KEY, uid bigint NOT NULL REFERENCES users, expires timestamptz NOT NULL);
CREATE INDEX session_uid ON sessions(uid);
CREATE INDEX session_exp ON sessions(expires);
CREATE TABLE limits(id text PRIMARY KEY, n int NOT NULL, expires timestamptz NOT NULL);
CREATE INDEX lim_exp ON limits(expires);
CREATE TABLE categories(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 fa text NOT NULL, en text NOT NULL, icon text NOT NULL, color text NOT NULL, position int NOT NULL DEFAULT 100,
 access int NOT NULL DEFAULT 0 CHECK(access BETWEEN 0 AND 2), archived bool NOT NULL DEFAULT false
);
CREATE TABLE topics(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, cid bigint NOT NULL REFERENCES categories, uid bigint NOT NULL REFERENCES users,
 title text NOT NULL, tags text[] NOT NULL DEFAULT '{}', created timestamptz NOT NULL DEFAULT now(), active timestamptz NOT NULL DEFAULT now(),
 pinned bool NOT NULL DEFAULT false, locked bool NOT NULL DEFAULT false, hidden bool NOT NULL DEFAULT false, answer bigint,
 views bigint NOT NULL DEFAULT 0 CHECK(views>=0), replies int NOT NULL DEFAULT 0, poll text[] NOT NULL DEFAULT '{}'
);
CREATE INDEX feed ON topics(pinned DESC,active DESC,id DESC) WHERE NOT hidden;
CREATE INDEX by_category ON topics(cid,pinned DESC,active DESC,id DESC) WHERE NOT hidden;
CREATE INDEX author_topics ON topics(uid,active DESC);
CREATE INDEX taglist ON topics USING gin(tags);
CREATE FUNCTION norm(text) RETURNS text LANGUAGE SQL IMMUTABLE STRICT PARALLEL SAFE AS $$
 SELECT lower(translate($1,'يكى‌','یکی '))
$$;
CREATE INDEX title_search ON topics USING gin(norm(title) gin_trgm_ops);
CREATE TABLE posts(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, tid bigint NOT NULL REFERENCES topics, uid bigint NOT NULL REFERENCES users, body text NOT NULL,
 root bool NOT NULL DEFAULT false, hidden bool NOT NULL DEFAULT false, created timestamptz NOT NULL DEFAULT now(), edited timestamptz,
 picture bytea, search tsvector GENERATED ALWAYS AS (to_tsvector('simple',norm(body))) STORED
);
CREATE UNIQUE INDEX one_root ON posts(tid) WHERE root;
CREATE INDEX thread ON posts(tid,root DESC,created,id) WHERE NOT hidden;
CREATE INDEX post_by_user ON posts(uid);
CREATE INDEX post_search ON posts USING gin(search);
ALTER TABLE topics ADD FOREIGN KEY(answer) REFERENCES posts;
CREATE TABLE revisions(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,pid bigint NOT NULL REFERENCES posts,uid bigint NOT NULL REFERENCES users, body text NOT NULL, at timestamptz DEFAULT now());
CREATE TABLE likes(pid bigint REFERENCES posts, uid bigint REFERENCES users, PRIMARY KEY(pid,uid));
CREATE TABLE bookmarks(uid bigint REFERENCES users,tid bigint REFERENCES topics, PRIMARY KEY(uid,tid));
CREATE TABLE watches(uid bigint REFERENCES users,tid bigint REFERENCES topics, PRIMARY KEY(uid,tid));
CREATE INDEX audience ON watches(tid);
CREATE TABLE votes(tid bigint REFERENCES topics, uid bigint REFERENCES users, choice int NOT NULL, PRIMARY KEY(tid,uid));
CREATE TABLE reports(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,uid bigint NOT NULL REFERENCES users,pid bigint NOT NULL REFERENCES posts,reason text NOT NULL,closed bool NOT NULL DEFAULT false,at timestamptz DEFAULT now());
CREATE UNIQUE INDEX open_report ON reports(uid,pid) WHERE NOT closed;
CREATE TABLE audit(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, uid bigint NOT NULL REFERENCES users, action text NOT NULL, target bigint, at timestamptz DEFAULT now());
CREATE TABLE notices(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, uid bigint NOT NULL REFERENCES users, actor bigint NOT NULL REFERENCES users,tid bigint NOT NULL REFERENCES topics,kind text NOT NULL,unread bool NOT NULL DEFAULT true,at timestamptz DEFAULT now());
CREATE INDEX notices_inbox ON notices(uid,id DESC);
CREATE TABLE mail(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, sender bigint NOT NULL REFERENCES users, recipient bigint NOT NULL REFERENCES users, body text NOT NULL, unread bool NOT NULL DEFAULT true, at timestamptz DEFAULT now());
CREATE INDEX mail_in ON mail(recipient,id DESC);
CREATE INDEX mail_out ON mail(sender,id DESC);
CREATE TABLE integrations(name text PRIMARY KEY,kind text NOT NULL, enabled bool NOT NULL DEFAULT false);
CREATE TABLE deliveries(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, plugin text NOT NULL REFERENCES integrations, pid bigint NOT NULL REFERENCES posts, event text NOT NULL, attempts int NOT NULL DEFAULT 0, due timestamptz DEFAULT now(), state text NOT NULL DEFAULT 'queued', error text NOT NULL DEFAULT '');
CREATE INDEX delivery_queue ON deliveries(due) WHERE state='queued';
CREATE TABLE bot_requests(uid bigint REFERENCES users, key text,tid bigint REFERENCES topics,PRIMARY KEY(uid,key));
CREATE TABLE legacy(source text,kind text,old_id bigint,new_id bigint NOT NULL, PRIMARY KEY(source,kind,old_id));
