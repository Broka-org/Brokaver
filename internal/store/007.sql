CREATE TABLE devices(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,sid bigint UNIQUE NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,endpoint text UNIQUE NOT NULL,p256dh text NOT NULL,auth text NOT NULL);
CREATE TABLE push_queue(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,device bigint NOT NULL REFERENCES devices ON DELETE CASCADE,tid bigint REFERENCES topics,due timestamptz NOT NULL DEFAULT now(),attempts int NOT NULL DEFAULT 0);
CREATE INDEX push_due ON push_queue(due);
CREATE FUNCTION enqueue_push() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE who bigint; topic bigint;
BEGIN
 IF TG_TABLE_NAME='mail' THEN who:=NEW.recipient; ELSE who:=NEW.uid; topic:=NEW.tid; END IF;
 INSERT INTO push_queue(device,tid) SELECT d.id,topic FROM sessions s JOIN devices d ON d.sid=s.id WHERE s.uid=who AND s.expires>now();
 RETURN NEW;
END $$;
CREATE TRIGGER push_notice AFTER INSERT ON notices FOR EACH ROW EXECUTE FUNCTION enqueue_push();
CREATE TRIGGER push_mail AFTER INSERT ON mail FOR EACH ROW EXECUTE FUNCTION enqueue_push();
