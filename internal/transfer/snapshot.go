package transfer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
)

type tableCopy struct {
	Name    string
	Columns []string
	Types   []string
	Rows    int64
	Digest  string
}
type snapshot struct {
	Format                         int
	Source, Site, Identity, Origin string
	Tables                         []tableCopy
	Objects                        *tableCopy
	Parents                        []string
}

var simpleName = regexp.MustCompile("^[a-z_][a-z0-9_]{0,62}$")
var damaged = errors.New("snapshot key, structure or integrity check failed")

func quoted(cols []string) string {
	q := make([]string, len(cols))
	for i, k := range cols {
		q[i] = pgx.Identifier{k}.Sanitize()
	}
	return strings.Join(q, ",")
}
func tableColumns(ctx context.Context, tx pgx.Tx, table string) (t tableCopy, err error) {
	t.Name = table
	err = tx.QueryRow(ctx, `SELECT array_agg(a.attname::text ORDER BY attnum),array_agg(format_type(a.atttypid,a.atttypmod) ORDER BY attnum)
 FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid WHERE c.relnamespace='public'::regnamespace AND c.relname=$1 AND a.attnum>0 AND NOT a.attisdropped AND a.attgenerated=''`, table).Scan(&t.Columns, &t.Types)
	return
}
func encryptFile(path string, recipient age.Recipient, write func(io.Writer) error) (string, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	w, err := age.Encrypt(io.MultiWriter(f, h), recipient)
	if err != nil {
		return "", err
	}
	if err = write(w); err != nil {
		return "", err
	}
	if err = w.Close(); err != nil {
		return "", err
	}
	if err = f.Sync(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), f.Close()
}

// 029 has no installation UUID. Retain a conservative migration marker
// based on the first account's immutable creation instant across an upgrade.
// Clones that share that account require an operator review.
const predecessor = `(SELECT left(encode(sha256(convert_to('broka/029/'||id||'/'||extract(epoch FROM joined)::text,'UTF8')),'hex'),32)::uuid FROM public.users ORDER BY id LIMIT 1)`

// Snapshot holds a single read-only MVCC snapshot, including the rows whose
// privileges, credentials or deployment settings must not become active.
func Snapshot(ctx context.Context, dsn, src, dir, keyPath string) (string, error) {
	if !sourceName.MatchString(src) || dsn == "" || dir == "" || keyPath == "" {
		return "", errors.New("need source, source DSN, new archive and separate key path")
	}
	// Do not allow a routine archive copy to include its own decryption key.
	archivePath, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	keyFile, err := filepath.Abs(keyPath)
	if err != nil || strings.HasPrefix(keyFile, archivePath+string(filepath.Separator)) {
		return "", errors.New("store the key outside the archive directory")
	}
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return "", errors.New("source connection failed")
	}
	defer c.Close(context.Background())
	tx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return "", err
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, "SET LOCAL search_path=pg_catalog,public; SET LOCAL row_security=off"); err != nil {
		return "", err
	}
	var names []string
	if err = tx.QueryRow(ctx, `SELECT array_agg(relname::text ORDER BY relname) FROM pg_class WHERE relnamespace='public'::regnamespace AND relkind IN ('r','p') AND NOT relispartition`).Scan(&names); err != nil {
		return "", err
	}
	var version string
	if err = tx.QueryRow(ctx, "SELECT max(name) FROM public.migrations").Scan(&version); err != nil || version != "029.sql" && version != "030.sql" {
		return "", errors.New("expected a Broka database at migration 029 or 030")
	}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return "", err
	}
	m := snapshot{Origin: os.Getenv("BROKA_LEGACY_ORIGIN"), Format: 1, Source: src, Identity: id.String()}
	siteQuery := "SELECT coalesce(" + predecessor + ",gen_random_uuid())::text"
	if version == "030.sql" {
		siteQuery = "SELECT site::text FROM public.site_identity"
		if err = tx.QueryRow(ctx, "SELECT ARRAY(SELECT site::text FROM public.merge_origins UNION SELECT marker::text FROM (SELECT "+predecessor+" marker) r WHERE marker IS NOT NULL)").Scan(&m.Parents); err != nil {
			return "", err
		}
	}
	if err = tx.QueryRow(ctx, siteQuery).Scan(&m.Site); err != nil {
		return "", err
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return "", err
	}
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		return "", err
	}
	pass := hex.EncodeToString(secret)
	key, err := os.OpenFile(keyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, err = key.WriteString(pass + "\n")
	if err == nil {
		err = key.Sync()
	}
	if e := key.Close(); err != nil || e != nil {
		return "", errors.New("could not persist snapshot key")
	}
	for _, n := range names {
		if !simpleName.MatchString(n) {
			return "", errors.New("unsupported source table name")
		}
		t, e := tableColumns(ctx, tx, n)
		if e != nil {
			return "", e
		}
		query := "COPY public." + quoted([]string{n}) + " (" + quoted(t.Columns) + ") TO STDOUT (FORMAT binary)"
		t.Digest, e = encryptFile(filepath.Join(dir, n+".age"), id.Recipient(), func(w io.Writer) error {
			tag, e := tx.Conn().PgConn().CopyTo(ctx, w, query)
			t.Rows = tag.RowsAffected()
			return e
		})
		if e != nil {
			return "", fmt.Errorf("snapshot table %s failed: %w", n, e)
		}
		m.Tables = append(m.Tables, t)
	}
	m.Objects, err = captureObjects(ctx, tx, dir, id.Recipient())
	if err != nil {
		return "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	// A random, operator-held secret authenticates the private manifest and
	// file hashes. Per-table age identities alone would not authenticate origin.
	recipient, err := age.NewScryptRecipient(pass)
	if err != nil {
		return "", err
	}
	recipient.SetWorkFactor(15)
	return encryptFile(filepath.Join(dir, "manifest.age"), recipient, func(w io.Writer) error { return json.NewEncoder(w).Encode(m) })
}
func openManifest(dir, keyPath, src string) (snapshot, string, error) {
	var m snapshot
	info, err := os.Lstat(keyPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 128 {
		return m, "", damaged
	}
	pass, err := os.ReadFile(keyPath)
	if err != nil {
		return m, "", damaged
	}
	id, err := age.NewScryptIdentity(strings.TrimSpace(string(pass)))
	if err != nil {
		return m, "", damaged
	}
	id.SetMaxWorkFactor(16)
	f, err := os.Open(filepath.Join(dir, "manifest.age"))
	if err != nil {
		return m, "", damaged
	}
	defer f.Close()
	hash := sha256.New()
	r, err := age.Decrypt(io.TeeReader(f, hash), id)
	if err != nil {
		return m, "", damaged
	}
	raw, err := io.ReadAll(io.LimitReader(r, 4<<20))
	if err != nil || len(raw) >= 4<<20 || json.Unmarshal(raw, &m) != nil || m.Source != src || m.Format != 1 || !sourceName.MatchString(src) {
		return m, "", damaged
	}
	return m, hex.EncodeToString(hash.Sum(nil)), nil
}
func (t tableCopy) decode(dir string, id age.Identity, read func(io.Reader) error) error {
	if !simpleName.MatchString(t.Name) {
		return damaged
	}
	f, err := os.Open(filepath.Join(dir, t.Name+".age"))
	if err != nil {
		return damaged
	}
	defer f.Close()
	hash := sha256.New()
	r, err := age.Decrypt(io.TeeReader(f, hash), id)
	if err != nil {
		return damaged
	}
	if err = read(r); err != nil {
		return err
	}
	if _, err = io.Copy(io.Discard, r); err != nil || hex.EncodeToString(hash.Sum(nil)) != t.Digest {
		return damaged
	}
	return nil
}

// Extract returns original binary COPY streams for offline recovery only.
// Never run SQL or install code from an imported database.
func Extract(dir, keyPath, src, out string) error {
	m, _, err := openManifest(dir, keyPath, src)
	if err != nil {
		return err
	}
	id, err := age.ParseX25519Identity(m.Identity)
	if err != nil {
		return damaged
	}
	if err = os.Mkdir(out, 0700); err != nil {
		return err
	}
	for _, t := range m.Tables {
		if err = t.decode(dir, id, func(r io.Reader) error {
			f, e := os.OpenFile(filepath.Join(out, t.Name+".copy"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				return e
			}
			_, e = io.Copy(f, r)
			if closeErr := f.Close(); e == nil {
				e = closeErr
			}
			return e
		}); err != nil {
			return err
		}
	}
	if m.Objects != nil {
		folder := filepath.Join(out, "storage")
		if err = os.Mkdir(folder, 0700); err != nil {
			return err
		}
		if err = m.objects(dir, id, func(key string, data []byte) error { return os.WriteFile(filepath.Join(folder, key), data, 0600) }); err != nil {
			return err
		}
	}
	raw, err := json.MarshalIndent(m.Tables, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "tables.json"), raw, 0600)
}
