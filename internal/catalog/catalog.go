// Package catalog verifies releases before use, regardless of the delivery channel.
package catalog

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const DefaultKey = "73580cdde506357179c6ba7be609bfeed5429b4c4970609ae3a0dcf9ceb638cd"

type Item struct {
	Engine                                bool `json:",omitempty"`
	ID, Kind, File, SHA256, Name, English string
	Bytes                                 int64
	Revision                              int64
	Targets, Requires                     []string
}
type Index struct {
	Version int64
	Items   []Item
}
type Signed struct {
	Payload   []byte
	Signature []byte
}

func Key() string {
	if s := os.Getenv("BROKA_RELEASE_KEY"); s != "" {
		return s
	}
	return DefaultKey
}

const Programs = "https://github.com/Broka-org/Broka/releases/latest/download"
const Packages = "https://github.com/Broka-org/Broka-Packages/releases/latest/download"

func Source() string {
	if s := os.Getenv("BROKA_CATALOG"); s != "" {
		return s
	}
	return Programs
}

var safe = regexp.MustCompile("^[a-z0-9][a-z0-9._-]{0,96}$")
var invalid = errors.New("invalid or untrusted release")

func (x Index) Find(id string) (Item, bool) {
	for _, i := range x.Items {
		if i.ID == id {
			return i, true
		}
	}
	return Item{}, false
}
func Decode(b []byte, key string) (Index, error) {
	var doc Signed
	var x Index
	pk, e := hex.DecodeString(key)
	if e != nil || len(pk) != ed25519.PublicKeySize || json.Unmarshal(b, &doc) != nil || !ed25519.Verify(pk, doc.Payload, doc.Signature) || json.Unmarshal(doc.Payload, &x) != nil || x.Version < 1 || len(x.Items) > 200 {
		return Index{}, invalid
	}
	ids := map[string]bool{}
	for _, i := range x.Items {
		if ids[i.ID] || ids[i.File] || !safe.MatchString(i.ID) || !safe.MatchString(i.File) || i.Bytes < 1 || i.Bytes > 100<<20 || len(i.SHA256) != 64 || i.File == "catalog.json" {
			return Index{}, invalid
		}
		ids[i.ID] = true
		ids[i.File] = true
	}
	return x, x.Validate()
}
func Fetch(ctx context.Context, base, file string, limit int64) ([]byte, error) {
	if !safe.MatchString(file) {
		return nil, invalid
	}
	var r io.ReadCloser
	if filepath.IsAbs(base) {
		f, e := os.Open(filepath.Join(base, file))
		if e != nil {
			return nil, e
		}
		r = f
	} else {
		u, e := url.Parse(strings.TrimRight(base, "/") + "/" + file)
		if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "https" {
			return nil, errors.New("configure a trusted HTTPS catalog or absolute release directory")
		}
		client := http.Client{Timeout: 90 * time.Second, CheckRedirect: func(q *http.Request, v []*http.Request) error {
			if len(v) > 6 || q.URL.Scheme != "https" || q.URL.User != nil {
				return invalid
			}
			h := q.URL.Hostname()
			if q.URL.Host == u.Host || u.Host == "github.com" && strings.HasSuffix(h, ".githubusercontent.com") {
				return nil
			}
			return invalid
		}}
		req, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
		if e != nil {
			return nil, e
		}
		res, e := client.Do(req)
		if e != nil {
			return nil, e
		}
		r = res.Body
		if res.StatusCode != 200 {
			r.Close()
			return nil, fmt.Errorf("catalog returned %d", res.StatusCode)
		}
	}
	defer r.Close()
	data, e := io.ReadAll(io.LimitReader(r, limit+1))
	if e != nil || int64(len(data)) > limit {
		return nil, invalid
	}
	return data, nil
}
func Load(ctx context.Context, base, key string) (Index, error) {
	b, e := Fetch(ctx, base, "catalog.json", 256<<10)
	if e != nil {
		return Index{}, e
	}
	return Decode(b, key)
}
func (i Item) Get(ctx context.Context, base string) ([]byte, error) {
	b, e := Fetch(ctx, base, i.File, i.Bytes)
	if e != nil {
		return nil, e
	}
	if int64(len(b)) != i.Bytes || fmt.Sprintf("%x", sha256.Sum256(b)) != i.SHA256 {
		return nil, invalid
	}
	return b, nil
}
func Sign(x Index, key []byte) ([]byte, error) {
	if len(key) != ed25519.SeedSize {
		return nil, invalid
	}
	b, e := json.Marshal(x)
	if e != nil {
		return nil, e
	}
	return json.Marshal(Signed{b, ed25519.Sign(ed25519.NewKeyFromSeed(key), b)})
}

// PackageSource lets the GitHub channel roll out reviewed add-ons without a
// new application release. Self-hosted combined catalogs keep their own origin.
func PackageSource() string {
	if base := os.Getenv("BROKA_PACKAGE_CATALOG"); base != "" {
		return base
	}
	return PackageSourceFor(Source())
}
func PackageSourceFor(origin string) string {
	base := strings.TrimRight(origin, "/")
	if strings.HasSuffix(base, "/programs") {
		return strings.TrimSuffix(base, "/programs") + "/packages"
	}
	if strings.EqualFold(base, "https://github.com/Broka-org/Broka/releases/latest/download") || strings.EqualFold(base, "https://github.com/TaymazRa/Broka/releases/latest/download") {
		return Packages
	}
	return base
}
