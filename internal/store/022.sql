CREATE TABLE package_state(
 package text NOT NULL,
 uid bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 data jsonb NOT NULL DEFAULT '{}' CHECK(jsonb_typeof(data)='object'),
 updated timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(package,uid)
);
CREATE INDEX ON package_state(uid);
CREATE TABLE package_site(
 package text PRIMARY KEY,
 data jsonb NOT NULL DEFAULT '{}' CHECK(jsonb_typeof(data)='object'),
 updated timestamptz NOT NULL DEFAULT now()
);
