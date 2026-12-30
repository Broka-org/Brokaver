-- Avoid repeatedly planning the full visibility query for each feed item.
-- Reject hidden rows early. Look up linked resources only when present.
-- All reads use the caller's snapshot, including the original of a reshare.
CREATE OR REPLACE FUNCTION social_visible(s social, viewer bigint, scope_ids bigint[])
RETURNS boolean LANGUAGE plpgsql STABLE AS $$
BEGIN
 IF s.removed OR viewer IS NULL THEN RETURN false; END IF;
 IF s.uid <> viewer THEN
  IF s.audience NOT IN ('public', 'followers') OR viewer = ANY(s.except_ids)
     OR (s.story AND NOT s.archive AND s.created <= now() - interval '24 hours') THEN
   RETURN false;
  END IF;
  IF s.audience = 'followers' AND NOT EXISTS (
   SELECT FROM relations r WHERE r.uid = viewer AND r.other = s.uid AND r.kind = 'follow'
  ) THEN RETURN false; END IF;
 END IF;
 IF viewer <> 0 THEN
  IF blocked_pair(s.uid, viewer) THEN RETURN false; END IF;
  IF s.wall <> s.uid AND blocked_pair(s.wall, viewer) THEN RETURN false; END IF;
 END IF;
 IF EXISTS (
  SELECT FROM users u WHERE u.id IN (s.wall, s.uid)
   AND (u.banned OR (u.id <> viewer AND (NOT u.listed OR u.private_profile OR (u.profile_members AND viewer = 0))))
 ) THEN RETURN false; END IF;
 IF s.tid IS NOT NULL AND NOT EXISTS (
  SELECT FROM topics t WHERE t.id = s.tid AND NOT t.hidden
   AND t.cid = ANY(scope_ids) AND NOT blocked_pair(t.uid, viewer)
 ) THEN RETURN false; END IF;
 IF s.pid IS NOT NULL AND NOT EXISTS (
  SELECT FROM posts p JOIN topics t ON t.id = p.tid
   WHERE p.id = s.pid AND NOT p.hidden AND NOT p.pending AND NOT t.hidden
   AND t.cid = ANY(scope_ids) AND NOT blocked_pair(p.uid, viewer) AND NOT blocked_pair(t.uid, viewer)
 ) THEN RETURN false; END IF;
 IF s.shared IS NULL THEN RETURN true; END IF;
 IF s.shared >= s.id THEN RETURN false; END IF;
 RETURN EXISTS (
  SELECT FROM social origin WHERE origin.id = s.shared AND origin.shared IS NULL
   AND social_visible(origin, viewer, scope_ids)
 );
END $$;
