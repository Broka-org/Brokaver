package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	escape "html"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

var pagesPort = flag.Int("pages-port", 7150, "loopback website listener (-run pages)")
var pageID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)
var domainLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var assetPart = regexp.MustCompile(`^[\p{L}\p{N}_-][\p{L}\p{N}_. -]{0,159}$`)

func pageBase() string { return filepath.Join(*target, "pages") }
func validHost(h string) bool {
	if len(h) > 253 || !strings.Contains(h, ".") || net.ParseIP(h) != nil {
		return false
	}
	for _, part := range strings.Split(h, ".") {
		if !domainLabel.MatchString(part) {
			return false
		}
	}
	return true
}
func pageRoutes() (map[string]string, error) {
	m := map[string]string{}
	b, e := os.ReadFile(filepath.Join(*target, "domains.json"))
	if errors.Is(e, fs.ErrNotExist) {
		return m, nil
	}
	if e != nil || json.Unmarshal(b, &m) != nil || m == nil {
		return nil, denied
	}
	for h, id := range m {
		if !validHost(h) || !pageID.MatchString(id) {
			return nil, denied
		}
	}
	return m, nil
}
func pageAddr() string { return "127.0.0.1:" + strconv.Itoa(*pagesPort) }
func pageProxy(m map[string]string) (string, error) {
	var s strings.Builder
	var hosts []string
	for h := range m {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	for _, h := range hosts {
		id := m[h]
		addr := pageAddr()
		if known(id) {
			a, e := current(id)
			if e != nil || strings.TrimSuffix(a.Origin, "/") != "https://"+h {
				return "", errors.New("use the HTTPS hostname configured at installation")
			}
			addr = a.Env["LISTEN"]
			ip, p, e := net.SplitHostPort(addr)
			n, err := strconv.Atoi(p)
			if e != nil || ip != "127.0.0.1" || err != nil || n < 1024 || n > 65535 || n == *port || n == *pagesPort || p != strconv.Itoa(n) {
				return "", denied
			}
		}
		fmt.Fprintf(&s, "%s {\n encode zstd gzip\n reverse_proxy %s\n}\n\n", h, addr)
	}
	return s.String(), nil
}
func discover() []string {
	var sites []string
	entries, _ := os.ReadDir(pageBase())
	for _, f := range entries {
		if !f.IsDir() || !pageID.MatchString(f.Name()) || known(f.Name()) {
			continue
		}
		info, e := os.Lstat(filepath.Join(pageBase(), f.Name(), "index.html"))
		if e == nil && info.Mode().IsRegular() {
			sites = append(sites, f.Name())
		}
	}
	for _, svc := range services {
		if _, e := current(svc); e == nil {
			sites = append(sites, svc)
		}
	}
	return sites
}
func pageAction(ctx context.Context, v url.Values, d map[string]any) (string, error) {
	if *pagesPort < 1024 || *pagesPort > 65535 || *pagesPort == *port {
		return "", denied
	}
	if e := os.MkdirAll(pageBase(), 0700); e != nil {
		return "", e
	}
	info, e := os.Lstat(pageBase())
	if e != nil || !info.IsDir() {
		return "", denied
	}
	m, e := pageRoutes()
	if e != nil {
		return "", e
	}
	id, h := v.Get("site"), strings.ToLower(strings.TrimSpace(v.Get("domain")))
	op := v.Get("mode")
	switch op {
	case "pages":
	case "create-page":
		title, body := strings.TrimSpace(v.Get("title")), strings.TrimSpace(v.Get("body"))
		if !pageID.MatchString(id) || known(id) || title == "" || len(title) > 400 || body == "" {
			return "", denied
		}
		dir := filepath.Join(pageBase(), id)
		if e = os.Mkdir(dir, 0700); e != nil {
			return "", e
		}
		title = escape.EscapeString(title)
		content := `<!doctype html><html dir="auto"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>` + title + `</title><style>body{color:#193146;background:#edf5f5;font:1.15rem/1.9 system-ui;margin:16vh auto;padding:2rem;max-width:48rem}h1{font-size:clamp(2rem,7vw,5rem);line-height:1.25}article{white-space:pre-wrap;overflow-wrap:anywhere}footer{margin-top:5rem;border-top:1px solid #99b5b5;padding-top:1rem;font-size:.85rem}</style><main><h1>` + title + `</h1><article>` + escape.EscapeString(body) + `</article></main><footer>بروکا · توسعه داده شده توسط تایماز</footer></html>`
		if e = atomic(filepath.Join(dir, "index.html"), []byte(content), 0600); e != nil {
			_ = os.Remove(dir)
			return "", e
		}
	case "map-page":
		if !validHost(h) || !slices.Contains(discover(), id) || m[h] != "" && m[h] != id {
			return "", denied
		}
		m[h] = id
	case "unmap-page":
		if m[h] == "" || m[h] != id {
			return "", denied
		}
		delete(m, h)
	case "dns-page":
		if m[h] == "" {
			return "", denied
		}
		deadline, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		ips, err := net.DefaultResolver.LookupHost(deadline, h)
		if err != nil {
			return "", err
		}
		d["DNS"] = h + " → " + strings.Join(ips, ", ")
	default:
		return "", denied
	}
	cfg, e := pageProxy(m)
	if e != nil {
		return "", e
	}
	if op == "map-page" || op == "unmap-page" {
		b, _ := json.Marshal(m)
		if e = atomic(filepath.Join(*target, "domains.json"), b, 0600); e != nil {
			return "", e
		}
	}
	if e = atomic(filepath.Join(*target, "Caddyfile.pages"), []byte(cfg), 0600); e != nil {
		return "", e
	}
	d["PageSites"] = discover()
	d["Domains"] = m
	d["Caddy"] = cfg
	d["Pages"] = true
	return "✓", nil
}
func pageFile(w http.ResponseWriter, r *http.Request) {
	h := strings.ToLower(r.Host)
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	m, e := pageRoutes()
	id := m[h]
	if e != nil || id == "" || known(id) || r.Method != "GET" && r.Method != "HEAD" {
		http.NotFound(w, r)
		return
	}
	file := strings.TrimPrefix(r.URL.Path, "/")
	if file == "" || strings.HasSuffix(file, "/") {
		file += "index.html"
	}
	for _, part := range strings.Split(file, "/") {
		if !assetPart.MatchString(part) {
			http.NotFound(w, r)
			return
		}
	}
	ext := strings.ToLower(path.Ext(file))
	if !slices.Contains([]string{".html", ".css", ".js", ".png", ".jpg", ".jpeg", ".webp", ".avif", ".ico", ".woff2", ".svg", ".txt", ".pdf", ".mp4", ".webm", ".xml"}, ext) {
		http.NotFound(w, r)
		return
	}
	for _, base := range []string{pageBase(), filepath.Join(pageBase(), id)} {
		if st, err := os.Lstat(base); err != nil || !st.IsDir() {
			http.NotFound(w, r)
			return
		}
	}
	dir, err := os.OpenRoot(filepath.Join(pageBase(), id))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer dir.Close()
	f, err := dir.Open(file)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'self'")
	w.Header().Set("Content-Type", mime.TypeByExtension(ext))
	http.ServeContent(w, r, file, st.ModTime(), f)
}
func servePages() error {
	if *pagesPort < 1024 || *pagesPort > 65535 || *pagesPort == *port {
		return denied
	}
	return (&http.Server{Addr: pageAddr(), Handler: http.HandlerFunc(pageFile), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 2 * time.Minute, IdleTimeout: 30 * time.Second}).ListenAndServe()
}
