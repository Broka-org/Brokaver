ALTER TABLE config ADD COLUMN bundle_epoch bigint NOT NULL DEFAULT 0,
 ADD COLUMN package_history jsonb NOT NULL DEFAULT '{}';

CREATE OR REPLACE FUNCTION enqueue_push() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE who bigint; topic bigint;
BEGIN
 IF NOT (SELECT 'push'=ANY(extensions) FROM config) THEN RETURN NEW; END IF;
 IF TG_TABLE_NAME='mail' THEN who:=NEW.recipient; ELSE who:=NEW.uid; topic:=NEW.tid; END IF;
 INSERT INTO push_queue(device,tid) SELECT d.id,topic FROM sessions s JOIN devices d ON d.sid=s.id WHERE s.uid=who AND s.expires>now();
 RETURN NEW;
END $$;
