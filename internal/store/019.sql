CREATE TABLE retired_objects(object_key text PRIMARY KEY);
ALTER TABLE posts ADD COLUMN object_key text;
ALTER TABLE posts ALTER COLUMN picture DROP NOT NULL;
CREATE UNIQUE INDEX ON posts(object_key) WHERE object_key IS NOT NULL AND picture IS NOT NULL;
CREATE FUNCTION posts_offload() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN
  IF OLD.object_key IS NOT NULL THEN INSERT INTO retired_objects VALUES(OLD.object_key) ON CONFLICT DO NOTHING; END IF;
  RETURN OLD;
 END IF;
 IF TG_OP='UPDATE' AND OLD.object_key IS NOT NULL THEN
  IF NEW.picture IS NULL AND OLD.picture IS NOT NULL AND NEW.object_key=OLD.object_key THEN RETURN NEW; END IF;
  INSERT INTO retired_objects VALUES(OLD.object_key) ON CONFLICT DO NOTHING;
 END IF;
 NEW.object_key=NULL;
 IF NEW.picture IS NOT NULL AND EXISTS(SELECT FROM config WHERE storage='s3') THEN NEW.object_key=gen_random_uuid()::text; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER posts_offload BEFORE INSERT OR UPDATE OF picture OR DELETE ON posts FOR EACH ROW EXECUTE FUNCTION posts_offload();
ALTER TABLE media ADD COLUMN object_key text;
ALTER TABLE media ALTER COLUMN picture DROP NOT NULL;
CREATE UNIQUE INDEX ON media(object_key) WHERE object_key IS NOT NULL AND picture IS NOT NULL;
CREATE FUNCTION media_offload() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN
  IF OLD.object_key IS NOT NULL THEN INSERT INTO retired_objects VALUES(OLD.object_key) ON CONFLICT DO NOTHING; END IF;
  RETURN OLD;
 END IF;
 IF TG_OP='UPDATE' AND OLD.object_key IS NOT NULL THEN
  IF NEW.picture IS NULL AND OLD.picture IS NOT NULL AND NEW.object_key=OLD.object_key THEN RETURN NEW; END IF;
  INSERT INTO retired_objects VALUES(OLD.object_key) ON CONFLICT DO NOTHING;
 END IF;
 NEW.object_key=NULL;
 IF NEW.picture IS NOT NULL AND EXISTS(SELECT FROM config WHERE storage='s3') THEN NEW.object_key=gen_random_uuid()::text; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER media_offload BEFORE INSERT OR UPDATE OF picture OR DELETE ON media FOR EACH ROW EXECUTE FUNCTION media_offload();
ALTER TABLE recordings ALTER COLUMN content SET STORAGE EXTERNAL;
