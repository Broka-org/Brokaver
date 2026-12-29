-- Existing history is retained as an explicitly labelled, read-only archive.
CREATE TABLE messenger_keys(
 uid bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
 box text NOT NULL, signing text NOT NULL, salt text NOT NULL,
 iv text NOT NULL, vault text NOT NULL, created timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE messenger_members(
 channel bigint REFERENCES channels ON DELETE CASCADE,
 uid bigint REFERENCES messenger_keys ON DELETE CASCADE,
 joined timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(channel,uid)
);
CREATE INDEX messenger_directory ON messenger_members(uid,channel);
CREATE TABLE messenger_receipts(
 uid bigint REFERENCES users ON DELETE CASCADE, nonce text NOT NULL, PRIMARY KEY(uid,nonce)
);
ALTER TABLE rooms ADD COLUMN seal_id uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE;
ALTER TABLE mail ADD COLUMN sealed boolean NOT NULL DEFAULT false;
ALTER TABLE room_posts ADD COLUMN sealed boolean NOT NULL DEFAULT false;
ALTER TABLE chat_lines ADD COLUMN sealed boolean NOT NULL DEFAULT false;
ALTER TABLE participants ADD COLUMN first_sealed bigint NOT NULL DEFAULT 0;
CREATE INDEX messenger_conversations ON mail(sender,recipient,id DESC);
