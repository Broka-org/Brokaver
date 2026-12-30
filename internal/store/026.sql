-- Preserve the measured size after a picture has been offloaded.
ALTER TABLE posts ADD COLUMN stored_size bigint NOT NULL DEFAULT 0;
ALTER TABLE media ADD COLUMN stored_size bigint NOT NULL DEFAULT 0;
UPDATE posts SET stored_size=octet_length(picture) WHERE picture IS NOT NULL;
UPDATE media SET stored_size=octet_length(picture) WHERE picture IS NOT NULL;
CREATE FUNCTION picture_size() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.picture IS NOT NULL THEN NEW.stored_size := octet_length(NEW.picture); END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER measure_picture BEFORE INSERT OR UPDATE OF picture ON posts FOR EACH ROW WHEN(NEW.picture IS NOT NULL) EXECUTE FUNCTION picture_size();
CREATE TRIGGER measure_media BEFORE INSERT OR UPDATE OF picture ON media FOR EACH ROW WHEN(NEW.picture IS NOT NULL) EXECUTE FUNCTION picture_size();
CREATE INDEX stored_pictures ON posts(uid) WHERE stored_size>0;
CREATE INDEX release_owner ON releases(uid);
CREATE INDEX media_post_size ON media(pid) WHERE stored_size>0;
CREATE FUNCTION upload_used(person bigint) RETURNS bigint LANGUAGE sql STABLE AS $$
 SELECT (coalesce((SELECT sum(bytes) FROM assets WHERE uid=person),0)
       +coalesce((SELECT sum(bytes) FROM recordings WHERE owner=person),0)
       +coalesce((SELECT sum(stored_size) FROM posts WHERE uid=person AND stored_size>0),0)
       +coalesce((SELECT sum(m.stored_size) FROM media m JOIN posts p ON p.id=m.pid WHERE p.uid=person AND m.stored_size>0),0)
       +coalesce((SELECT sum(octet_length(asset)) FROM releases WHERE uid=person),0))::bigint
$$;
CREATE FUNCTION allowed_file(person bigint, ext text, n bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT NOT EXISTS (
   SELECT FROM asset_rules a
   CROSS JOIN LATERAL (SELECT regexp_split_to_array(lower(a.allowlist),'[,،[:space:]]+') ok,
                              regexp_split_to_array(lower(a.denylist),'[,،[:space:]]+') bad) x
   WHERE (a.kind='all' OR a.kind='user' AND subject=person::text
      OR a.kind='role' AND a.subject=(SELECT role FROM users WHERE id=person)
      OR a.kind='team' AND EXISTS(SELECT FROM memberships WHERE uid=person AND team::text=a.subject AND (expires IS NULL OR expires>now())))
   AND (n>a.mb::bigint*1048576 OR n+upload_used(person)>a.quota::bigint*1048576
     OR x.bad && ARRAY['*',ext,'.'||ext] AND (ext<>'' OR '*'=ANY(x.bad))
     OR a.allowlist<>'' AND NOT ('*'=ANY(x.ok) OR ext<>'' AND x.ok && ARRAY[ext,'.'||ext]))
 )
$$;
