-- Preserve typed references across explicit identity-key changes. A deleted
-- destination is tombstoned so a reused number can never inherit old links.
CREATE INDEX legacy_destination ON legacy(kind,new_id);
CREATE FUNCTION keep_legacy_ref() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN
  UPDATE legacy SET new_id=-OLD.id WHERE kind=TG_ARGV[0] AND new_id=OLD.id;
 ELSIF NEW.id<>OLD.id THEN
  UPDATE legacy SET new_id=NEW.id WHERE kind=TG_ARGV[0] AND new_id=OLD.id;
 END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER remap_user AFTER DELETE OR UPDATE OF id ON users FOR EACH ROW EXECUTE FUNCTION keep_legacy_ref('user');
CREATE TRIGGER remap_category AFTER DELETE OR UPDATE OF id ON categories FOR EACH ROW EXECUTE FUNCTION keep_legacy_ref('category');
CREATE TRIGGER remap_topic AFTER DELETE OR UPDATE OF id ON topics FOR EACH ROW EXECUTE FUNCTION keep_legacy_ref('topic');
CREATE TRIGGER remap_post AFTER DELETE OR UPDATE OF id ON posts FOR EACH ROW EXECUTE FUNCTION keep_legacy_ref('post');
CREATE TRIGGER remap_profile AFTER DELETE OR UPDATE OF id ON social FOR EACH ROW EXECUTE FUNCTION keep_legacy_ref('profile');
CREATE TRIGGER remap_comment AFTER DELETE OR UPDATE OF id ON social_comments FOR EACH ROW EXECUTE FUNCTION keep_legacy_ref('comment');

-- Existing ignores predate administrator protection.
DELETE FROM relations r USING users u WHERE r.other=u.id AND u.role='admin' AND r.kind IN ('ignore','block');
