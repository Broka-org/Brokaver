package main

import (
	"crypto/subtle"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

// Read the local administrator token before allowing a large upload. A browser
// filename never determines a destination path or an executable command.
func receiveExport(w http.ResponseWriter, r *http.Request, secret string) (string, error) {
	const size = 512 << 20
	r.Body = http.MaxBytesReader(w, r.Body, size+65536)
	m, e := r.MultipartReader()
	if e != nil {
		return "", denied
	}
	fields := url.Values{"mode": {"preview"}, "service": {"broka"}, "format": {"jsonl"}}
	for _, key := range []string{"token", "namespace", "legacy_origin"} {
		p, e := m.NextPart()
		if e != nil || p.FormName() != key || p.FileName() != "" {
			return "", denied
		}
		b, e := io.ReadAll(io.LimitReader(p, 2049))
		if e != nil || len(b) > 2048 {
			return "", denied
		}
		if key == "token" {
			if subtle.ConstantTimeCompare(b, []byte(secret)) != 1 {
				return "", denied
			}
			continue
		}
		fields.Set(key, string(b))
	}
	if !sourcePattern.MatchString(fields.Get("namespace")) {
		return "", denied
	}
	p, e := m.NextPart()
	if e != nil || p.FormName() != "archive" || p.FileName() == "" {
		return "", denied
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Minute))
	f, e := os.CreateTemp(*target, ".staging-")
	if e != nil {
		return "", denied
	}
	name := f.Name()
	n, copyErr := io.Copy(f, io.LimitReader(p, size+1))
	syncErr := f.Sync()
	closeErr := f.Close()
	if n < 1 || n > size || copyErr != nil || syncErr != nil || closeErr != nil {
		os.Remove(name)
		return "", denied
	}
	if _, e = m.NextPart(); e != io.EOF {
		os.Remove(name)
		return "", denied
	}
	r.PostForm = fields
	return name, nil
}
