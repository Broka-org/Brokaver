CREATE TABLE arena_questions(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,kind text NOT NULL,body text NOT NULL,author bigint NOT NULL REFERENCES users);
CREATE TABLE arena_tables(code text PRIMARY KEY,host bigint NOT NULL REFERENCES users,game text NOT NULL,title text NOT NULL,open boolean NOT NULL,revision bigint NOT NULL DEFAULT 1,players bigint[] NOT NULL,state jsonb NOT NULL DEFAULT '{}',created timestamptz NOT NULL DEFAULT now(),updated timestamptz NOT NULL DEFAULT now());
CREATE INDEX open_tables ON arena_tables(updated DESC) WHERE open;
CREATE TABLE arena_presence(code text REFERENCES arena_tables ON DELETE CASCADE,uid bigint REFERENCES users,online timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(code,uid));
CREATE TABLE arena_signals(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,code text REFERENCES arena_tables ON DELETE CASCADE,sender bigint REFERENCES users,recipient bigint REFERENCES users,body text NOT NULL,created timestamptz NOT NULL DEFAULT now());
CREATE INDEX signal_inbox ON arena_signals(code,recipient,id);
