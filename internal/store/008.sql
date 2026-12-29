CREATE TABLE media(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,pid bigint NOT NULL REFERENCES posts, picture bytea NOT NULL);
CREATE INDEX media_pid ON media(pid,id);
CREATE INDEX posts_with_images ON posts(id DESC) WHERE picture IS NOT NULL AND NOT hidden;
CREATE TABLE resources(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,tid bigint UNIQUE NOT NULL REFERENCES topics, downloads bigint NOT NULL DEFAULT 0);
CREATE TABLE releases(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,rid bigint NOT NULL REFERENCES resources,uid bigint NOT NULL REFERENCES users,version text NOT NULL,notes text NOT NULL,ext text NOT NULL CHECK(ext IN ('txt','pdf')),asset bytea NOT NULL,created timestamptz NOT NULL DEFAULT now(),UNIQUE(rid,version));
CREATE INDEX resource_versions ON releases(rid,id DESC);
CREATE TABLE reviews(rid bigint REFERENCES resources,uid bigint REFERENCES users,stars int NOT NULL CHECK(stars BETWEEN 1 AND 5),body text NOT NULL,updated timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(rid,uid));
-- A post holds its topic lock only for one page of notifications. Workers
-- commit the cursor and notices together, so a retry cannot double deliver.
ALTER TABLE watches ADD COLUMN joined timestamptz NOT NULL DEFAULT statement_timestamp();
ALTER TABLE category_watches ADD COLUMN joined timestamptz NOT NULL DEFAULT statement_timestamp();
CREATE INDEX watch_page ON watches(tid,uid);
CREATE TABLE fanout(pid bigint PRIMARY KEY REFERENCES posts,last_uid bigint NOT NULL,stamp timestamptz NOT NULL,mentioned bigint[] NOT NULL);
CREATE INDEX notices_unread ON notices(uid,tid) WHERE unread;
CREATE FUNCTION notify_page(post_id bigint,cursor_uid bigint,cutoff timestamptz,skip_uids bigint[]) RETURNS void LANGUAGE plpgsql AS $$
DECLARE postrow record; audience bigint[];
BEGIN
 SELECT p.tid,p.uid,p.root,t.cid INTO postrow FROM posts p JOIN topics t ON t.id=p.tid
 WHERE p.id=post_id AND NOT p.hidden AND NOT t.hidden;
 IF NOT FOUND THEN RETURN; END IF;
 IF postrow.root THEN
  audience:=ARRAY(SELECT uid FROM category_watches WHERE cid=postrow.cid AND uid>cursor_uid AND joined<=cutoff ORDER BY uid LIMIT 129);
 ELSE
  audience:=ARRAY(SELECT uid FROM watches WHERE tid=postrow.tid AND uid>cursor_uid AND joined<=cutoff ORDER BY uid LIMIT 129);
 END IF;
 INSERT INTO notices(uid,actor,tid,kind)
 SELECT who,postrow.uid,postrow.tid,CASE WHEN postrow.root THEN 'topic' ELSE 'reply' END
 FROM unnest(audience[:128]) AS a(who)
 WHERE who<>postrow.uid AND who<>ALL(skip_uids) AND NOT EXISTS(
  SELECT FROM relations WHERE uid=who AND other=postrow.uid AND kind='ignore');
 IF cardinality(audience)>128 THEN
  INSERT INTO fanout VALUES(post_id,audience[128],cutoff,skip_uids);
 END IF;
END $$;
CREATE FUNCTION next_notifications() RETURNS boolean LANGUAGE plpgsql AS $$
DECLARE task fanout%ROWTYPE;
BEGIN
 DELETE FROM fanout WHERE pid=(SELECT pid FROM fanout ORDER BY pid FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING * INTO task;
 IF NOT FOUND THEN RETURN false; END IF;
 PERFORM notify_page(task.pid,task.last_uid,task.stamp,task.mentioned);
 RETURN true;
END $$;
