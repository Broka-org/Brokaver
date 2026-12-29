CREATE TABLE forum_logo(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), body bytea NOT NULL);
