ALTER TABLE config ADD COLUMN density text NOT NULL DEFAULT 'normal',
 ADD COLUMN corners text NOT NULL DEFAULT 'round', ADD COLUMN challenge_fa text NOT NULL DEFAULT '',
 ADD COLUMN challenge_en text NOT NULL DEFAULT '', ADD COLUMN answer text NOT NULL DEFAULT '';
CREATE TABLE attributes(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,fa text UNIQUE NOT NULL,en text UNIQUE NOT NULL,enabled boolean NOT NULL DEFAULT true);
CREATE TABLE attributes_public(uid bigint REFERENCES users,field bigint REFERENCES attributes,value text NOT NULL, PRIMARY KEY(uid,field));
CREATE SEQUENCE reaction_seq;
CREATE TABLE reactions(code text PRIMARY KEY DEFAULT ('custom'||nextval('reaction_seq'::regclass)),symbol text NOT NULL,fa text NOT NULL,en text NOT NULL,enabled boolean NOT NULL DEFAULT true);
INSERT INTO reactions(code,symbol,fa,en) VALUES('love','❤️','دوست داشتم','Love'),('laugh','😂','خنده','Laugh'),('wow','😮','شگفت‌زده','Wow'),('sad','😢','ناراحت','Sad'),('thanks','🙏','سپاس','Thanks');
