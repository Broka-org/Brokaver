-- Provider credentials are never part of config (which is exposed to themes).
CREATE TABLE ai_service (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 endpoint text NOT NULL, model text NOT NULL, vision text NOT NULL, audio text NOT NULL,
 secret bytea NOT NULL, enabled boolean NOT NULL DEFAULT true,
 daily integer NOT NULL DEFAULT 500 CHECK(daily BETWEEN 1 AND 100000),
 personal integer NOT NULL DEFAULT 20 CHECK(personal BETWEEN 1 AND 10000),
 disabled text[] NOT NULL DEFAULT '{}', revision bigint NOT NULL DEFAULT 1,
 changed timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE ai_meter(day date NOT NULL DEFAULT CURRENT_DATE, actor bigint NOT NULL, feature text NOT NULL,
 calls int NOT NULL DEFAULT 0, successes int NOT NULL DEFAULT 0, PRIMARY KEY(day,actor,feature));
CREATE TABLE ai_person(
 uid bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
 consent text[] NOT NULL DEFAULT '{}', accepted text NOT NULL DEFAULT '',
 portrait jsonb, mood text NOT NULL DEFAULT 'calm', presence text NOT NULL DEFAULT 'hidden',
 reactions boolean NOT NULL DEFAULT false, handwriting bytea, ink boolean NOT NULL DEFAULT false,
 default_font boolean NOT NULL DEFAULT false, introduction text NOT NULL DEFAULT '', tags text NOT NULL DEFAULT ''
);
CREATE TABLE ai_brand(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), design jsonb NOT NULL,
 seasonal boolean NOT NULL DEFAULT false);
ALTER TABLE memberships ADD COLUMN cohort int CHECK(cohort BETWEEN 1000 AND 2999);
CREATE TABLE distinctions(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 team bigint REFERENCES teams ON DELETE CASCADE, cohort int,
 label text NOT NULL CHECK(length(label) BETWEEN 1 AND 80), symbol text NOT NULL, color text NOT NULL,
 detail text NOT NULL DEFAULT '', enabled boolean NOT NULL DEFAULT true, CHECK(cohort IS NULL OR team IS NOT NULL)
);
CREATE TABLE distinctions_grants(badge bigint REFERENCES distinctions ON DELETE CASCADE, uid bigint REFERENCES users ON DELETE CASCADE,
 expires timestamptz, PRIMARY KEY (badge,uid));
CREATE INDEX distinctions_grants_person ON distinctions_grants(uid);
CREATE TABLE reaction_values(kind text NOT NULL CHECK(kind IN ('topic','social')),code text NOT NULL,
 points integer NOT NULL CHECK(points BETWEEN -1000 AND 1000),PRIMARY KEY(kind,code));
CREATE INDEX likes_scores ON likes(pid,reaction);
CREATE INDEX social_author_active ON social(uid,id DESC) WHERE NOT removed;
CREATE INDEX ai_opt_in ON ai_person USING gin(consent);

ALTER TABLE posts ADD COLUMN site_type boolean NOT NULL DEFAULT false;
ALTER TABLE social ADD COLUMN site_type boolean NOT NULL DEFAULT false;
CREATE INDEX discussion_visible_by_id ON posts(tid,id DESC) WHERE NOT hidden AND NOT pending;
