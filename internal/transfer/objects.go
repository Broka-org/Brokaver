package transfer

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
)

// Never use an endpoint, credentials or a filesystem path from an imported
// database. Require an administrator-provided mirror of the object prefix.
var objectName = regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$")

const maxObject = 128 << 20
const objectQuery = `SELECT object_key,bytes FROM assets WHERE object_key IS NOT NULL
 UNION SELECT object_key,stored_size FROM posts WHERE object_key IS NOT NULL AND picture IS NULL
 UNION SELECT object_key,stored_size FROM media WHERE object_key IS NOT NULL AND picture IS NULL
 UNION SELECT id::text,bytes FROM recordings WHERE backend='s3' ORDER BY 1`

func captureObjects(ctx context.Context, tx pgx.Tx, dir string, recipient age.Recipient) (*tableCopy, error) {
	rows, err := tx.Query(ctx, objectQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	root, err := os.OpenRoot(os.Getenv("BROKA_SOURCE_OBJECTS"))
	if err != nil {
		return nil, errors.New("set BROKA_SOURCE_OBJECTS to a private mirror of the source object prefix")
	}
	defer root.Close()
	folder := filepath.Join(dir, "storage")
	if err = os.Mkdir(folder, 0700); err != nil {
		return nil, err
	}
	obj := &tableCopy{Name: "objects"}
	obj.Digest, err = encryptFile(filepath.Join(folder, "objects.age"), recipient, func(w io.Writer) error {
		for {
			var key string
			var size int64
			if e := rows.Scan(&key, &size); e != nil {
				return e
			}
			if !objectName.MatchString(key) {
				return errors.New("unsupported object name")
			}
			st, e := root.Lstat(key)
			if e != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > maxObject || size != 0 && size != st.Size() {
				return errors.New("missing, oversized or inconsistent source object")
			}
			if e = binary.Write(w, binary.BigEndian, uint16(len(key))); e != nil {
				return e
			}
			if _, e = io.WriteString(w, key); e != nil {
				return e
			}
			if e = binary.Write(w, binary.BigEndian, st.Size()); e != nil {
				return e
			}
			f, e := root.Open(key)
			if e != nil {
				return e
			}
			_, e = io.CopyN(w, f, st.Size())
			f.Close()
			if e != nil {
				return e
			}
			obj.Rows++
			if !rows.Next() {
				return rows.Err()
			}
		}
	})
	return obj, err
}

func (doc snapshot) objects(dir string, id age.Identity, consume func(string, []byte) error) error {
	if doc.Objects == nil {
		return nil
	}
	return doc.Objects.decode(filepath.Join(dir, "storage"), id, func(r io.Reader) error {
		for i := int64(0); i < doc.Objects.Rows; i++ {
			var l uint16
			var size int64
			if binary.Read(r, binary.BigEndian, &l) != nil || l == 0 || l > 128 {
				return damaged
			}
			key := make([]byte, l)
			if _, e := io.ReadFull(r, key); e != nil || !objectName.Match(key) {
				return damaged
			}
			if binary.Read(r, binary.BigEndian, &size) != nil || size < 1 || size > maxObject {
				return damaged
			}
			data := make([]byte, size)
			if _, e := io.ReadFull(r, data); e != nil {
				return damaged
			}
			if err := consume(string(key), data); err != nil {
				return err
			}
		}
		return nil
	})
}
func (m *merger) hydrate(doc snapshot, dir string, id age.Identity) error {
	if doc.Objects == nil {
		return nil
	}
	if err := m.exec("CREATE TEMP TABLE source_objects(key text PRIMARY KEY, data bytea NOT NULL) ON COMMIT DROP"); err != nil {
		return err
	}
	if err := doc.objects(dir, id, func(key string, data []byte) error {
		return m.exec("INSERT INTO source_objects VALUES($1,$2)", key, data)
	}); err != nil {
		return err
	}
	return m.exec(`ANALYZE source_objects;
 UPDATE b_assets SET content=data,object_key=NULL FROM source_objects WHERE object_key=key AND bytes=octet_length(data);
 UPDATE b_posts SET picture=data,object_key=NULL FROM source_objects WHERE object_key=key AND picture IS NULL AND stored_size IN (0,octet_length(data));
 UPDATE b_media SET picture=data,object_key=NULL FROM source_objects WHERE object_key=key AND picture IS NULL AND stored_size IN (0,octet_length(data));
 UPDATE b_recordings SET backend='local',content=data FROM source_objects WHERE id::text=key AND backend='s3' AND bytes=octet_length(data)`)
}
