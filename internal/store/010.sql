-- Small independent counters avoid taking the topic row lock for page views.
-- Fold into the long-term, indexed count in the same transaction as deletion.
CREATE TABLE view_deltas(tid bigint NOT NULL,lane smallint NOT NULL,delta bigint NOT NULL,PRIMARY KEY(tid,lane)) WITH(fillfactor=70);
CREATE FUNCTION fold_views() RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE n bigint;
BEGIN
 IF NOT pg_try_advisory_xact_lock(4732040) THEN RETURN 0; END IF;
 WITH jobs AS MATERIALIZED (
  SELECT tid,lane FROM view_deltas ORDER BY tid,lane LIMIT 4096 FOR UPDATE SKIP LOCKED
 ), moved AS (
  DELETE FROM view_deltas v USING jobs j WHERE v.tid=j.tid AND v.lane=j.lane RETURNING v.tid,v.delta
 ), totals AS (
  SELECT tid,sum(delta) AS number FROM moved GROUP BY tid
 ), applied AS (
  UPDATE topics SET views=views+number FROM totals WHERE id=totals.tid RETURNING number
 )
 SELECT coalesce(sum(number),0) INTO n FROM applied;
 RETURN n;
END $$;
CREATE TABLE portraits(id int GENERATED ALWAYS AS IDENTITY (START WITH 100) PRIMARY KEY,uid bigint NOT NULL UNIQUE REFERENCES users,picture bytea NOT NULL);
