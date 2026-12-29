-- Keep imported identities out of public member listings until activation.
ALTER TABLE users ADD COLUMN listed boolean NOT NULL DEFAULT true;
UPDATE users u SET listed=false FROM legacy l WHERE l.kind='user' AND l.new_id=u.id AND u.pass IS NULL;
