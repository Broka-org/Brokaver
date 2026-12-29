ALTER TABLE config ADD COLUMN display text NOT NULL DEFAULT '{}',
 ADD COLUMN site_fa text NOT NULL DEFAULT 'بروکا', ADD COLUMN site_en text NOT NULL DEFAULT 'Broka',
 ADD COLUMN welcome_fa text NOT NULL DEFAULT 'به بروکا خوش اومدی!',
 ADD COLUMN welcome_en text NOT NULL DEFAULT 'Welcome to Broka!',
 ADD COLUMN intro_fa text NOT NULL DEFAULT 'جایی برای پرسیدن، یاد گرفتن و به اشتراک گذاشتن تجربه‌ها',
 ADD COLUMN intro_en text NOT NULL DEFAULT 'Ask questions, learn and share your experience.',
 ADD COLUMN hide_banner boolean NOT NULL DEFAULT false,
 ADD COLUMN chat_enabled boolean NOT NULL DEFAULT true,
 ADD COLUMN blog_category bigint REFERENCES categories,
 ADD COLUMN blog_enabled bool NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN display text NOT NULL DEFAULT '{}';
CREATE TABLE channels(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 fa text NOT NULL, en text NOT NULL, cid bigint REFERENCES categories,
 topic text NOT NULL DEFAULT '', slow int NOT NULL DEFAULT 0 CHECK(slow BETWEEN 0 AND 3600),
 locked boolean NOT NULL DEFAULT false, archived boolean NOT NULL DEFAULT false,
 pin bigint, version bigint NOT NULL DEFAULT 0
);
CREATE TABLE chat_lines(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, channel bigint NOT NULL REFERENCES channels, uid bigint NOT NULL REFERENCES users,
 body text NOT NULL, posted timestamptz NOT NULL DEFAULT clock_timestamp(), removed boolean NOT NULL DEFAULT false, reply bigint REFERENCES chat_lines
);
ALTER TABLE channels ADD FOREIGN KEY(pin) REFERENCES chat_lines;
CREATE INDEX chat_stream ON chat_lines(channel,id DESC) WHERE NOT removed;
CREATE INDEX chat_flood ON chat_lines(channel,uid,posted DESC);
CREATE TABLE blog_links(article text PRIMARY KEY,tid bigint UNIQUE REFERENCES topics,revision bigint NOT NULL,withdrawn boolean NOT NULL DEFAULT false,source_url text NOT NULL);
ALTER TABLE config ADD COLUMN blog_author bigint REFERENCES users;
