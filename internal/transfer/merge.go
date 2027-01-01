package transfer

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Order is dependency order. Cycles are completed in a second pass.
// Everything outside this explicit policy is retained in the sealed archive
// only. In particular, do not activate imported credentials for running
// sessions, staff grants, integrations, arbitrary plugin state or jobs.
const liveTables = `users teams memberships categories portraits attributes attributes_public
topics posts topic_options revisions media resources releases reviews likes ratings votes bookmarks
watches progress category_watches collections relations notices warnings security_events
reports cases case_notes sanctions distinctions distinctions_grants
assets topic_assets social social_comments social_reactions recordings
incognito_blocks incognito_notes arena_questions factors recovery_codes
messenger_keys messenger_receipts mail rooms room_posts participants channels messenger_members chat_lines
view_deltas ai_person`

type MergeResult struct {
	Digest                                        string
	Imported, Archived, Renamed, Aliases, Demoted int64
	Already                                       bool
}
type merger struct {
	context.Context
	pgx.Tx
	src, origin string
	tables      map[string]tableCopy
	ids         map[string]bool
	result      MergeResult
}

func (m *merger) exec(sql string, args ...any) error {
	_, err := m.Exec(m.Context, sql, args...)
	return err
}

func Merge(ctx context.Context, db *pgxpool.Pool, src, dir, keyPath, approved string, apply bool) (MergeResult, error) {
	var zero MergeResult
	doc, digest, err := openManifest(dir, keyPath, src)
	if err != nil {
		return zero, err
	}
	if apply && approved != digest {
		return zero, errors.New("review the current archive digest before applying")
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback(context.Background())
	m := merger{Context: ctx, Tx: tx, src: src, origin: doc.Origin, tables: map[string]tableCopy{}, ids: map[string]bool{}, result: MergeResult{Digest: digest}}
	if err = m.exec(`SET LOCAL search_path=pg_catalog,public; SET LOCAL lock_timeout='10s'; SET LOCAL row_security=off; SELECT pg_advisory_xact_lock(4732002)`); err != nil {
		return zero, err
	}
	var same, exists, conflict bool
	err = tx.QueryRow(ctx, `SELECT site=$1,EXISTS(SELECT FROM merge_runs WHERE source=$2 AND manifest=$3),
 EXISTS(SELECT FROM merge_runs WHERE source=$2 OR origin=$1 OR manifest=$3) OR EXISTS(SELECT FROM legacy WHERE source=$2) FROM site_identity`, doc.Site, src, digest).Scan(&same, &exists, &conflict)
	if err != nil {
		return zero, err
	}
	if same {
		return zero, errors.New("source and destination are the same site")
	}
	if exists {
		m.result.Already = true
		return m.result, nil
	}
	if conflict {
		return zero, errors.New("source namespace or origin has already been imported")
	}
	origins := append(doc.Parents, doc.Site)
	var overlap bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM merge_origins WHERE site::text=ANY($1::text[])) OR EXISTS(SELECT FROM site_identity WHERE site::text=ANY($1::text[])) OR coalesce("+predecessor+"::text=ANY($1::text[]),false)", origins).Scan(&overlap); err != nil {
		return zero, err
	}
	if overlap {
		return zero, errors.New("shared origin or cyclic merge, review installation history")
	}
	if err = m.stage(doc, dir); err != nil {
		return zero, err
	}
	if err = m.allocate(); err != nil {
		return zero, err
	}
	if err = m.prepare(); err != nil {
		return zero, err
	}
	for _, n := range strings.Fields(liveTables) {
		if err = m.insert(n); err != nil {
			return zero, fmt.Errorf("merge table %s: %w", n, err)
		}
	}
	if err = m.finish(); err != nil {
		return zero, err
	}
	if err = m.exec("INSERT INTO merge_runs(source,origin,manifest,imported,archived) VALUES($1,$2,$3,$4,$5)", src, doc.Site, digest, m.result.Imported, m.result.Archived); err != nil {
		return zero, err
	}
	if err = m.exec("INSERT INTO merge_origins SELECT DISTINCT origin::uuid,$1 FROM unnest($2::text[]) origin", src, origins); err != nil {
		return zero, err
	}
	if err = m.exec("SET CONSTRAINTS ALL IMMEDIATE"); err != nil {
		return zero, err
	}
	if apply {
		if err = tx.Commit(ctx); err != nil {
			return zero, err
		}
	}
	return m.result, nil
}

func (m *merger) stage(doc snapshot, dir string) error {
	id, err := age.ParseX25519Identity(doc.Identity)
	if err != nil {
		return damaged
	}
	for _, t := range doc.Tables {
		n := t.Name
		active := slices.Contains(strings.Fields(liveTables), n)
		needed := active || n == "wire_messages" || n == "wire_readers" || n == "reactions" || n == "legacy" || n == "legacy_source"
		if !needed {
			if err = t.decode(dir, id, func(io.Reader) error { return nil }); err != nil {
				return err
			}
			m.result.Archived += t.Rows
			continue
		}
		target, e := tableColumns(m.Context, m.Tx, n)
		if e != nil {
			return e
		}
		if n == "messenger_keys" && !slices.Contains(t.Columns, "vault_uid") {
			target.Columns = target.Columns[:len(target.Columns)-1]
			target.Types = target.Types[:len(target.Types)-1]
		}
		if !slices.Equal(target.Columns, t.Columns) || !slices.Equal(target.Types, t.Types) {
			return fmt.Errorf("unexpected layout for %s", n)
		}
		if err = m.exec("CREATE TEMP TABLE b_" + n + " ON COMMIT DROP AS SELECT * FROM public." + n + " WITH NO DATA"); err != nil {
			return err
		}
		err = t.decode(dir, id, func(r io.Reader) error {
			tag, e := m.Conn().PgConn().CopyFrom(m.Context, r, "COPY pg_temp.b_"+n+" ("+quoted(t.Columns)+") FROM STDIN (FORMAT binary)")
			if e != nil {
				return e
			}
			if tag.RowsAffected() != t.Rows {
				return damaged
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("staging %s: %w", n, err)
		}
		if t.Rows > 500 {
			if err = m.exec("ANALYZE pg_temp.b_" + n); err != nil {
				return err
			}
		}
		m.tables[n] = t
		if !active {
			m.result.Archived += t.Rows
		}
	}
	for _, n := range strings.Fields(liveTables + " reactions legacy legacy_source") {
		if _, ok := m.tables[n]; !ok {
			return fmt.Errorf("missing source table %s", n)
		}
	}
	for _, n := range []string{"wire_readers", "wire_messages"} {
		if _, ok := m.tables[n]; !ok {
			if err = m.exec("CREATE TEMP TABLE b_" + n + " ON COMMIT DROP AS SELECT * FROM public." + n + " WITH NO DATA"); err != nil {
				return err
			}
		}
	}
	return m.hydrate(doc, dir, id)
}

func (m *merger) allocate() error {
	// Transactional RESTART, not nextval/setval. Even the sequences roll back
	// on a preview, a constraint failure or an interrupted transfer.
	names := strings.Fields(liveTables)
	if err := m.exec("LOCK TABLE " + strings.Join(names, ",") + ",legacy,legacy_source,reactions IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return err
	}
	for _, n := range names {
		if !slices.Contains(m.tables[n].Columns, "id") || n == "recordings" {
			continue
		}
		m.ids[n] = true
		if err := m.exec("CREATE UNIQUE INDEX ON b_" + n + "(id)"); err != nil {
			return err
		}
		if m.tables[n].Rows == 0 {
			continue
		}
		var seq string
		var start int64
		if err := m.QueryRow(m.Context, `SELECT c.relname FROM pg_class c WHERE c.oid=pg_get_serial_sequence($1,'id')::regclass AND c.relnamespace='public'::regnamespace`, n).Scan(&seq); err != nil {
			return err
		}
		if !simpleName.MatchString(seq) {
			return damaged
		}
		if err := m.QueryRow(m.Context, "SELECT greatest(coalesce((SELECT max(id) FROM "+n+"),0),last_value-CASE WHEN is_called THEN 0 ELSE 1 END) FROM public."+seq).Scan(&start); err != nil {
			return err
		}
		if err := m.exec("INSERT INTO merge_ids SELECT $1,$2,id,$3::bigint+row_number() OVER(ORDER BY id) FROM b_"+n, m.src, n, start); err != nil {
			return err
		}
		if err := m.exec("ALTER SEQUENCE public." + seq + " RESTART WITH " + strconv.FormatInt(start+m.tables[n].Rows+1, 10)); err != nil {
			return err
		}
	}
	return m.exec(`CREATE TEMP TABLE idmap ON COMMIT DROP AS SELECT entity,original,destination FROM merge_ids WHERE source=$1`, m.src)
}

func (m *merger) prepare() error {
	if err := m.exec(`CREATE UNIQUE INDEX ON idmap(entity,original); ANALYZE idmap;
 CREATE OR REPLACE FUNCTION pg_temp.mid(k text,n bigint) RETURNS bigint LANGUAGE plpgsql STRICT STABLE AS $$
 DECLARE v bigint; BEGIN SELECT destination INTO STRICT v FROM pg_temp.idmap WHERE entity=k AND original=n; RETURN v; END $$;
 CREATE UNIQUE INDEX ON b_users(id,role);
 CREATE INDEX ON b_room_posts(room,id);
 CREATE UNIQUE INDEX ON b_rooms(seal_id);
 CREATE UNIQUE INDEX ON b_wire_messages(entity,message);
 CREATE TEMP TABLE b_realms ON COMMIT DROP AS SELECT realm,gen_random_uuid() AS dest FROM (SELECT DISTINCT realm FROM b_wire_readers) q;
 CREATE UNIQUE INDEX ON b_realms(realm);`); err != nil {
		return err
	}
	var external bool
	if err := m.QueryRow(m.Context, `SELECT EXISTS(SELECT FROM b_assets WHERE object_key IS NOT NULL)
 OR EXISTS(SELECT FROM b_posts WHERE object_key IS NOT NULL AND picture IS NULL)
 OR EXISTS(SELECT FROM b_media WHERE object_key IS NOT NULL AND picture IS NULL)
 OR EXISTS(SELECT FROM b_recordings WHERE backend='s3')`).Scan(&external); err != nil {
		return err
	}
	if external {
		return errors.New("external objects require hydration from the source store before merging")
	}
	// No user-controlled identifier is silently bound to an existing account.
	// The source name and address stay in the operator's encrypted snapshot.
	if err := m.QueryRow(m.Context, `SELECT count(*) FILTER(WHERE EXISTS(SELECT FROM users d WHERE lower(d.name)=lower(s.name))),
 count(*) FILTER(WHERE EXISTS(SELECT FROM users d WHERE lower(d.email)=lower(s.email))),
 count(*) FILTER(WHERE role IN ('admin','mod')) FROM b_users s`).Scan(&m.result.Renamed, &m.result.Aliases, &m.result.Demoted); err != nil {
		return err
	}
	if err := m.exec(`UPDATE b_users s SET name='member_'||pg_temp.mid('users',id)||'_'||left(replace(gen_random_uuid()::text,'-',''),10)
 WHERE EXISTS(SELECT FROM users d WHERE lower(d.name)=lower(s.name));
 UPDATE b_users s SET email='import-'||gen_random_uuid()::text||'@merge.invalid',verified=false
 WHERE EXISTS(SELECT FROM users d WHERE lower(d.email)=lower(s.email));
 UPDATE b_teams s SET name=left(s.name,24)||'_'||left(replace(gen_random_uuid()::text,'-',''),14) WHERE EXISTS(SELECT FROM teams d WHERE d.name=s.name);
 UPDATE b_attributes s SET fa=left(s.fa,24)||'_'||left(replace(gen_random_uuid()::text,'-',''),14),en=left(s.en,24)||'_'||left(replace(gen_random_uuid()::text,'-',''),14) WHERE EXISTS(SELECT FROM attributes d WHERE d.fa=s.fa OR d.en=s.en);
 CREATE TEMP TABLE recording_map ON COMMIT DROP AS SELECT s.id original,CASE WHEN d.id IS NULL THEN s.id ELSE gen_random_uuid() END destination FROM b_recordings s LEFT JOIN recordings d USING(id);
 CREATE UNIQUE INDEX ON recording_map(original);
 UPDATE b_recordings s SET id=m.destination FROM recording_map m WHERE s.id=m.original AND s.id<>m.destination;
 CREATE TEMP TABLE b_reaction_map ON COMMIT DROP AS SELECT s.code,CASE WHEN d.symbol=s.symbol OR (d.code IS NULL AND s.code !~ '^custom[0-9]+$') THEN s.code ELSE 'm'||left(replace(gen_random_uuid()::text,'-',''),12) END dest FROM b_reactions s LEFT JOIN reactions d USING(code);
 INSERT INTO reactions(code,symbol,fa,en,enabled) SELECT m.dest,r.symbol,r.fa,r.en,r.enabled FROM b_reactions r JOIN b_reaction_map m USING(code) ON CONFLICT(code) DO NOTHING;
 UPDATE b_likes l SET reaction=m.dest FROM b_reaction_map m WHERE l.reaction=m.code AND m.dest<>m.code`); err != nil {
		return err
	}
	if err := m.exec("INSERT INTO merge_recordings SELECT $1,original,destination FROM recording_map", m.src); err != nil {
		return err
	}
	if err := m.rekey(); err != nil {
		return err
	}
	return m.remapText()
}
func (m *merger) rekey() error {
	if m.tables["factors"].Rows == 0 {
		return nil
	}
	box := func(env string) (cipher.AEAD, error) {
		raw, e := hex.DecodeString(os.Getenv(env))
		if e != nil || len(raw) != 32 {
			return nil, fmt.Errorf("missing %s for MFA transfer", env)
		}
		defer clear(raw)
		c, e := aes.NewCipher(raw)
		if e != nil {
			return nil, e
		}
		return cipher.NewGCMWithRandomNonce(c)
	}
	from, e := box("BROKA_SOURCE_MFA_KEY")
	if e != nil {
		return e
	}
	to, e := box("BROKA_MFA_KEY")
	if e != nil {
		return e
	}
	var cursor int64
	for {
		rows, e := m.Query(m.Context, "SELECT uid,pg_temp.mid('users',uid),secret FROM b_factors WHERE uid>$1 ORDER BY uid LIMIT 256", cursor)
		if e != nil {
			return e
		}
		batch := &pgx.Batch{}
		for rows.Next() {
			var uid, dest int64
			var secret []byte
			if e = rows.Scan(&uid, &dest, &secret); e != nil {
				rows.Close()
				return e
			}
			seed, e := from.Open(nil, nil, secret, []byte(fmt.Sprint(uid)))
			if e != nil {
				rows.Close()
				return errors.New("MFA source key rejected")
			}
			wrapped := to.Seal(nil, nil, seed, []byte(fmt.Sprint(dest)))
			clear(seed)
			batch.Queue("UPDATE b_factors SET secret=$1 WHERE uid=$2", wrapped, uid)
			cursor = uid
		}
		if e = rows.Err(); e != nil {
			return e
		}
		if batch.Len() == 0 {
			return nil
		}
		if e = m.SendBatch(m.Context, batch).Close(); e != nil {
			return e
		}
	}
}
