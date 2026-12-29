CREATE INDEX recent_topics ON topics(active DESC,id DESC) WHERE NOT hidden;
CREATE INDEX published ON topics(created DESC,id DESC) WHERE NOT hidden;
CREATE INDEX recent_posts ON posts(id DESC) INCLUDE (uid,tid) WHERE NOT hidden;
CREATE INDEX popular ON topics(replies DESC,views DESC,id DESC) WHERE NOT hidden;
CREATE INDEX unread_mail ON mail(recipient) WHERE unread;
CREATE INDEX unread_notices ON notices(uid) WHERE unread;
CREATE INDEX user_search ON users USING gin(norm(name) gin_trgm_ops);
CREATE TABLE progress(uid bigint REFERENCES users, tid bigint REFERENCES topics, pid bigint NOT NULL REFERENCES posts, PRIMARY KEY(uid,tid));
CREATE INDEX unread_posts ON posts(tid,id) INCLUDE(uid) WHERE NOT hidden;
