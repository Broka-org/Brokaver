// Package transfer streams exports into a transaction-local staging table.
// Legacy IDs are namespaced so two forums can both have a thread #1.
package transfer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Record struct {
	Wall   int64  `json:"wall,omitempty"`
	Parent int64  `json:"parent,omitempty"`
	Syntax string `json:"syntax,omitempty"`

	Kind     string `json:"kind"`
	ID       int64  `json:"id"`
	Name     string `json:"name,omitempty"`
	Email    string `json:"email,omitempty"`
	User     int64  `json:"user,omitempty"`
	Category int64  `json:"category,omitempty"`
	Topic    int64  `json:"topic,omitempty"`
	Body     string `json:"body,omitempty"`
	Created  int64  `json:"created,omitempty"`
	Views    int64  `json:"views,omitempty"`
	Root     bool   `json:"root,omitempty"`
	Locked   bool   `json:"locked,omitempty"`
	Pinned   bool   `json:"pinned,omitempty"`
}
type Stats struct{ Read, Inserted, Skipped int64 }

var sourceName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,48}$`)

func (v Record) valid() bool {
	if v.ID < 0 || v.Views < 0 || v.Created < 0 || v.Created > 253402300799 || len(v.Name) > 3000 || len(v.Email) > 320 {
		return false
	}
	switch v.Kind {
	case "user", "category":
		return v.Name != ""
	case "topic":
		return v.Name != "" && v.Category > 0
	case "profile":
		return v.Wall > 0 && len(v.Body) <= 1000000
	case "comment":
		return v.Parent > 0 && len(v.Body) <= 1000000
	case "post":
		return v.Topic > 0 && len(v.Body) <= 1000000
	}
	return false
}
func Import(ctx context.Context, db *pgxpool.Pool, src string, in io.Reader, apply bool) (Stats, error) {
	var s Stats
	if !sourceName.MatchString(src) {
		return s, fmt.Errorf("source needs a stable identifier")
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return s, err
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(4732002);
 CREATE TEMP TABLE stage(kind text,old bigint,name text,email text,author bigint,category bigint,topic bigint,body text,created timestamptz,views bigint,root bool,locked bool,pinned bool,wall bigint,parent bigint,original jsonb, dest bigint,PRIMARY KEY(kind,old)) ON COMMIT DROP`); err != nil {
		return s, err
	}
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 65536), 6<<20)
	cols := strings.Fields("kind old name email author category topic body created views root locked pinned wall parent original")
	line := 0
	s.Read, err = tx.CopyFrom(ctx, pgx.Identifier{"stage"}, cols, pgx.CopyFromFunc(func() ([]any, error) {
		for scan.Scan() {
			line++
			raw := bytes.TrimSpace(scan.Bytes())
			if len(raw) == 0 {
				continue
			}
			var v Record
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if !utf8.Valid(raw) || dec.Decode(&v) != nil || dec.Decode(&struct{}{}) != io.EOF {
				return nil, fmt.Errorf("line %d: invalid record or unknown field", line)
			}
			v.Name = strings.TrimSpace(v.Name)
			v.Email = strings.ToLower(strings.TrimSpace(v.Email))
			if !v.valid() {
				return nil, fmt.Errorf("line %d: invalid %q", line, v.Kind)
			}
			created := time.Now()
			if v.Created > 0 {
				created = time.Unix(v.Created, 0)
			}
			if v.Syntax != "" && v.Syntax != "xenforo" && v.Syntax != "phpbb" {
				return nil, fmt.Errorf("unknown body syntax")
			}
			if v.Body != "" {
				v.Body = refs(src, v.Body)
				if v.Syntax != "" {
					v.Body = convert(v.Body, v.Syntax == "phpbb")
				}
			}
			return []any{v.Kind, v.ID, v.Name, v.Email, v.User, v.Category, v.Topic, v.Body, created, v.Views, v.Root, v.Locked, v.Pinned, v.Wall, v.Parent, string(raw)}, nil
		}
		return nil, scan.Err()
	}))
	if err != nil {
		return s, fmt.Errorf("stage near line %d: %w", line, err)
	}
	if s.Read == 0 {
		return s, fmt.Errorf("empty input")
	}
	var conflicts int64
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM stage s JOIN legacy_source l ON l.source=$1 AND s.kind=l.kind AND s.old=l.old_id WHERE s.original<>l.original`, src).Scan(&conflicts); err != nil {
		return s, err
	}
	if conflicts != 0 {
		return s, fmt.Errorf("%d existing source records have changed, stopping without overwriting", conflicts)
	}
	res, err := tx.Exec(ctx, "DELETE FROM stage s USING legacy l WHERE l.source=$1 AND l.kind=s.kind AND l.old_id=s.old", src)
	if err != nil {
		return s, err
	}
	s.Skipped = res.RowsAffected()
	s.Inserted = s.Read - s.Skipped
	// Allocate all identifiers before resolving references. Input order is irrelevant.
	for _, k := range []struct{ name, table string }{{"user", "users"}, {"category", "categories"}, {"topic", "topics"}, {"post", "posts"}, {"profile", "social"}, {"comment", "social_comments"}} {
		_, err = tx.Exec(ctx, "UPDATE stage SET dest=nextval(pg_get_serial_sequence('"+k.table+"','id')) WHERE kind=$1", k.name)
		if err != nil {
			return s, err
		}
	}
	if _, err = tx.Exec(ctx, "INSERT INTO legacy SELECT $1,kind,old,dest FROM stage", src); err != nil {
		return s, err
	}
	for _, q := range []string{
		`INSERT INTO legacy_source SELECT $1,kind,old,original FROM stage`,
		`INSERT INTO users(id,name,email,joined,listed) OVERRIDING SYSTEM VALUE SELECT dest,name,nullif(email,''),created,false FROM stage WHERE kind='user'`,
		`INSERT INTO categories(id,fa,en,access,icon,color) OVERRIDING SYSTEM VALUE SELECT dest,name,name,2,'messages-square','blue' FROM stage WHERE kind='category'`,
		`INSERT INTO topics(id,uid,cid,title,created,active,views,locked,pinned) OVERRIDING SYSTEM VALUE
 SELECT s.dest,u.new_id,c.new_id,s.name,s.created,s.created,s.views,s.locked,s.pinned FROM stage s
 LEFT JOIN legacy u ON u.source=$1 AND u.kind='user' AND u.old_id=s.author
 LEFT JOIN legacy c ON c.source=$1 AND c.kind='category' AND c.old_id=s.category WHERE s.kind='topic'`,
		`INSERT INTO posts(id,uid,tid,body,created,root) OVERRIDING SYSTEM VALUE
 SELECT s.dest,u.new_id,t.new_id,s.body,s.created,s.root FROM stage s
 LEFT JOIN legacy u ON u.source=$1 AND u.kind='user' AND u.old_id=s.author
 LEFT JOIN legacy t ON t.source=$1 AND t.kind='topic' AND t.old_id=s.topic WHERE s.kind='post'`,
		`INSERT INTO social(id,uid,wall,body,audience,created) OVERRIDING SYSTEM VALUE SELECT s.dest,a.new_id,w.new_id,s.body,'public',s.created FROM stage s
 LEFT JOIN legacy a ON a.source=$1 AND a.kind='user' AND a.old_id=s.author
 LEFT JOIN legacy w ON w.source=$1 AND w.kind='user' AND w.old_id=s.wall WHERE s.kind='profile'`,
		`INSERT INTO social_comments(id,entry,uid,body,created) OVERRIDING SYSTEM VALUE SELECT s.dest,w.new_id,a.new_id,s.body,s.created FROM stage s
 LEFT JOIN legacy a ON a.source=$1 AND a.kind='user' AND a.old_id=s.author
 LEFT JOIN legacy w ON w.source=$1 AND w.kind='profile' AND w.old_id=s.parent WHERE s.kind='comment'`,
		`UPDATE topics SET active=agg.at,replies=agg.n FROM (SELECT p.tid,max(p.created) AS at,count(*) FILTER(WHERE NOT p.root) AS n FROM posts p
 JOIN (SELECT DISTINCT p.tid FROM stage s JOIN posts p ON p.id=s.dest WHERE s.kind='post') changed ON changed.tid=p.tid
 WHERE NOT p.hidden GROUP BY p.tid) agg WHERE topics.id=agg.tid`,
	} {
		var args []any
		if strings.Contains(q, "$1") {
			args = []any{src}
		}
		if _, err = tx.Exec(ctx, q, args...); err != nil {
			return s, fmt.Errorf("import %s: %w", strings.Fields(q)[2], err)
		}
	}
	var invalid int64
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM stage s WHERE s.kind='topic' AND NOT EXISTS(SELECT FROM posts p WHERE p.tid=s.dest AND p.root)`).Scan(&invalid); err != nil {
		return s, err
	}
	if invalid != 0 {
		return s, fmt.Errorf("%d topics without a root post", invalid)
	}
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM stage s CROSS JOIN LATERAL regexp_matches(s.body,'/ref/'||$1||'/(user|topic|post)/([0-9]+)','g') m WHERE NOT EXISTS(SELECT FROM legacy l WHERE l.source=$1 AND l.kind=m[1] AND l.old_id=m[2]::bigint)`, src).Scan(&invalid); err != nil {
		return s, err
	}
	if invalid != 0 {
		return s, fmt.Errorf("%d unresolved inline references, transaction canceled", invalid)
	}
	if apply {
		return s, tx.Commit(ctx)
	}
	return s, tx.Rollback(ctx)
}
