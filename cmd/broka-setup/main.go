// A loopback-only installer. Use SSH port forwarding for remote setup.
package main

import (
	"broka/internal/catalog"
	"broka/internal/releases"
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed wizard.html
var html string
var target = flag.String("root", "broka-data", "installation directory")
var port = flag.Int("port", 7139, "local setup port")
var source = flag.String("source", catalog.Source(), "HTTPS release directory, GitHub owner/repo or local directory")
var run = flag.String("run", "", "run the installed Broka")
var update = flag.String("update", "", "update an installed service")
var services = []string{"broka"}

type state struct {
	Version                   int64
	Source, Key, File, Origin string
	Receipt                   []byte
	Env                       map[string]string
}

func token() string {
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func known(id string) bool {
	for _, v := range services {
		if id == v {
			return true
		}
	}
	return false
}
func filename(id string) string { return filepath.Join(*target, id+".json") }
func current(id string) (state, error) {
	var s state
	if !known(id) {
		return s, errors.New("unknown service")
	}
	b, e := os.ReadFile(filename(id))
	if e != nil {
		return s, e
	}
	e = json.Unmarshal(b, &s)
	// Switch old official mirror installations without rewriting operator-owned
	// custom channels, keys, or the database. Persist on the next upgrade.
	if e == nil && s.Env != nil && s.Key == catalog.DefaultKey && strings.HasPrefix(s.Source, "https://") && strings.EqualFold(strings.TrimRight(s.Source, "/"), "https://github.com/TaymazRa/Broka/releases/latest/download") {
		old := catalog.PackageSourceFor(s.Source)
		s.Source = catalog.Programs
		s.Env["BROKA_CATALOG"] = s.Source
		if v := s.Env["BROKA_PACKAGE_CATALOG"]; v == "" || v == old {
			s.Env["BROKA_PACKAGE_CATALOG"] = catalog.Packages
		}
	}
	return s, e
}
func env(s state) []string {
	out := []string{}
	for _, v := range os.Environ() {
		k, _, _ := strings.Cut(v, "=")
		if _, ok := s.Env[k]; !ok && k != "BROKA_SOURCE_MFA_KEY" && k != "BROKA_SOURCE_URL" && k != "BROKA_SOURCE_OBJECTS" && k != "BROKA_PASSWORD" && k != "BROKA_EMAIL" && k != "BROKA_NAME" && k != "BROKA_PRESET" && k != "BROKA_BOOTSTRAP" && k != "BROKA_AI_TOKEN" && k != "BROKA_AI_SETUP" && k != "BROKA_AI_INSTALL" && k != "BROKA_MESSAGES_INSTALL" {
			out = append(out, v)
		}
	}
	for k, v := range s.Env {
		out = append(out, k+"="+v)
	}
	return out
}
func atomic(f string, b []byte, m os.FileMode) error {
	tmp, e := os.CreateTemp(*target, ".new-")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	if _, e = tmp.Write(b); e == nil {
		e = tmp.Chmod(m)
	}
	if e == nil {
		e = tmp.Sync()
	}
	ce := tmp.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(tmp.Name(), f)
}
func channel(s string) string {
	if s != "" && !strings.Contains(s, ":") && !filepath.IsAbs(s) && strings.Count(s, "/") == 1 {
		return "https://github.com/" + s + "/releases/latest/download"
	}
	return strings.TrimSuffix(s, "/")
}

// Keep local directories, third-party mirrors and alternate trust roots isolated.
func releaseReceipt(ctx context.Context, s *state) ([]byte, error) {
	return resolveRelease(ctx, s, nil)
}
func resolveRelease(ctx context.Context, s *state, packages *releases.Feed) ([]byte, error) {
	if s.Key != catalog.DefaultKey || (s.Source != catalog.Programs && s.Source != releases.Mirror) {
		return catalog.Fetch(ctx, s.Source, "catalog.json", 256<<10)
	}
	feeds, err := releases.Official(ctx)
	if err != nil {
		return nil, err
	}
	if s.Env == nil {
		s.Env = map[string]string{}
	}
	if p := s.Env["BROKA_PACKAGE_CATALOG"]; p == "" || p == catalog.Packages || p == releases.Mirror {
		s.Env["BROKA_PACKAGE_CATALOG"] = feeds.Packages.Source
		if packages != nil {
			*packages = feeds.Packages
		}
	}
	s.Source = feeds.Programs.Source
	return feeds.Programs.Receipt, nil
}

func apply(ctx context.Context, id string, v url.Values, upgrade bool) (string, error) {
	if !known(id) {
		return "", errors.New("unknown product")
	}
	lock, e := os.OpenFile(filepath.Join(*target, ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return "", e
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return "", errors.New("busy")
	}
	s, e := current(id)
	if upgrade {
		if e != nil {
			return "", errors.New("install first")
		}
	} else {
		if !errors.Is(e, os.ErrNotExist) {
			return "", errors.New("already installed")
		}
		user, mail, pass := v.Get("name"), v.Get("email"), v.Get("password")
		if user == "" || mail == "" || len(pass) < 12 || len(pass) > 256 || pass != v.Get("repeat") {
			return "", errors.New("check administrator name, email and passwords")
		}
		n, _ := strconv.Atoi(v.Get("port"))
		base := strings.TrimSuffix(v.Get("base"), "/")
		u, err := url.Parse(base)
		if err != nil || n < 1024 || n > 65535 || u.Hostname() == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || !(u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")) {
			return "", errors.New("enter an HTTPS origin and a local port")
		}
		listen := "127.0.0.1:" + strconv.Itoa(n)
		l, e := net.Listen("tcp", listen)
		if e != nil {
			return "", errors.New("port in use")
		}
		l.Close()
		d := v.Get("dsn")
		if !strings.HasPrefix(d, "postgres://") && !strings.HasPrefix(d, "postgresql://") {
			return "", errors.New("use a PostgreSQL URL")
		}
		for _, other := range services {
			if a, e := current(other); e == nil && (a.Env["LISTEN"] == listen || a.Env["DATABASE_URL"] == d) {
				return "", errors.New("choose a separate database and port")
			}
		}
		origin := channel(*source)
		if origin == "" {
			origin = channel(strings.TrimSpace(v.Get("source")))
			if !strings.HasPrefix(origin, "https://") {
				return "", errors.New("choose a GitHub repository or HTTPS source")
			}
		}
		s = state{Source: origin, Key: catalog.Key(), Origin: base, Env: map[string]string{"LISTEN": listen, "DATABASE_URL": d, "BASE_URL": base, "BROKA_MFA_KEY": token()}}
	}
	var packages releases.Feed
	receipt, e := resolveRelease(ctx, &s, &packages)
	if e != nil {
		return "", errors.New("cannot download release index")
	}
	idx, e := catalog.Decode(receipt, s.Key)
	s.Receipt = receipt
	if e != nil {
		return "", errors.New("cannot verify catalog")
	}
	if idx.Version <= s.Version {
		return "", errors.New("no newer signed release")
	}
	item, ok := idx.Find(id)
	if !ok || item.Kind != "program" || item.File != id+"-linux-amd64" {
		return "", errors.New("product unavailable")
	}
	data, e := releaseFile(ctx, item, s.Source, s.Key, idx.Version)
	if e != nil {
		return "", errors.New("download or integrity check failed")
	}
	s.Env["BROKA_CATALOG"] = s.Source
	if !upgrade && os.Getenv("BROKA_PACKAGE_CATALOG") != "" {
		s.Env["BROKA_PACKAGE_CATALOG"] = os.Getenv("BROKA_PACKAGE_CATALOG")
	}
	s.Env["BROKA_RELEASE_KEY"] = s.Key
	s.Version = idx.Version
	s.Env["BROKA_BUILD"] = strconv.FormatInt(idx.Version, 10)
	s.File = filepath.Join(*target, fmt.Sprintf("%s-%d", id, s.Version))
	if e = atomic(s.File, data, 0700); e != nil {
		return "", e
	}
	b, e := json.Marshal(s)
	if e != nil {
		return "", e
	}
	staged := filename(id) + ".pending"
	if e = atomic(staged, b, 0600); e != nil {
		return "", e
	}
	defer os.Remove(staged)
	action := "migrate"
	if !upgrade {
		action = "admin"
	}
	cmd := exec.CommandContext(ctx, s.File, action)
	if selection := selectedPackages(v); !upgrade && len(selection) > 0 && packages.Source != "" && os.Getenv("BROKA_PACKAGE_CATALOG") == "" {
		dir, err := os.MkdirTemp(*target, ".install-")
		if err != nil {
			return "", errors.New("cannot prepare temporary package directory")
		}
		defer os.RemoveAll(dir)
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", errors.New("invalid installation directory")
		}
		if err = stageSelection(ctx, abs, packages, selection); err != nil {
			return "", err
		}
		s.Env["BROKA_PACKAGE_CATALOG"] = abs
	}
	cmd.Env = env(s)
	if !upgrade {
		cmd.Env = append(cmd.Env, "BROKA_BOOTSTRAP=1", "BROKA_PRESET="+v.Get("preset"), "BROKA_NAME="+v.Get("name"), "BROKA_EMAIL="+v.Get("email"), "BROKA_PASSWORD="+v.Get("password"))
		if v.Get("messages") == "on" {
			cmd.Env = append(cmd.Env, "BROKA_MESSAGES_INSTALL=yes")
		}
		if v.Get("ai_setup") == "on" || v.Get("ai_install") == "on" {
			cmd.Env = append(cmd.Env, "BROKA_AI_INSTALL=yes")
		}
		if v.Get("ai_setup") == "on" {
			cmd.Env = append(cmd.Env, "BROKA_AI_SETUP=yes")
			for _, k := range []string{"url", "model", "vision", "audio", "token"} {
				v0 := strings.TrimSpace(v.Get("ai_" + k))
				cmd.Env = append(cmd.Env, "BROKA_AI_"+strings.ToUpper(k)+"="+v0)
			}
		}
	}
	if cmd.Run() != nil {
		return "", errors.New("database, migration or account check failed. Use an empty database on first install")
	}
	if e = os.Rename(staged, filename(id)); e != nil {
		return "", e
	}
	return fmt.Sprintf("%s • v%d  ✓   broka-setup -root %q -run %s", id, s.Version, *target, id), nil
}
func check(e error) {
	if e != nil {
		log.Fatal(e)
	}
}
func main() {
	flag.Parse()
	var e error
	*target, e = filepath.Abs(*target)
	check(e)
	if *run == "pages" {
		check(servePages())
		return
	}
	if *run != "" {
		s, e := current(*run)
		check(e)
		check(verified(s, *run))
		check(syscall.Exec(s.File, []string{s.File, "serve"}, env(s)))
		return
	}
	check(os.MkdirAll(*target, 0700))
	info, e := os.Lstat(*target)
	check(e)
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		log.Fatal("use a dedicated private directory with mode 0700")
	}
	if *update != "" {
		msg, e := apply(context.Background(), *update, nil, true)
		check(e)
		fmt.Println(msg)
		return
	}
	go watch()
	browser := new(releases.Browser)
	go browser.Watch()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	stopped := make(chan struct{})
	go func() { manager.monitor(ctx); close(stopped) }()
	page := template.Must(template.New("wizard").Parse(html))
	host := "127.0.0.1:" + strconv.Itoa(*port)
	secret := token()
	var mu sync.Mutex
	srv := http.Server{Addr: host, ReadTimeout: 12 * time.Second, WriteTimeout: 31 * time.Minute, IdleTimeout: 30 * time.Second, ReadHeaderTimeout: 5 * time.Second}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		if r.Host == host && r.URL.Path == "/releases" && r.Method == "GET" {
			installed := map[string]int64{"broka-setup": releases.Build}
			for _, id := range services {
				if s, e := current(id); e == nil {
					installed[id] = s.Version
				}
			}
			browser.Serve(w, r, installed)
			return
		}
		if r.Host != host || r.URL.Path != "/" || (r.Method != "GET" && r.Method != "POST") {
			http.NotFound(w, r)
			return
		}
		d := map[string]any{"Source": channel(*source), "EN": r.URL.Query().Get("lang") == "en"}
		if r.Method == "POST" {
			if r.Header.Get("Origin") != "http://"+host {
				http.Error(w, "invalid setup origin", 403)
				return
			}
			if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
				upload, e := receiveExport(w, r, secret)
				if e != nil {
					http.Error(w, "invalid setup upload", 403)
					return
				}
				defer os.Remove(upload)
				d["exportPath"] = upload
			} else {
				r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
				if r.ParseForm() != nil || subtle.ConstantTimeCompare([]byte(secret), []byte(r.PostForm.Get("token"))) != 1 {
					http.Error(w, "invalid setup session", 403)
					return
				}
			}
			mu.Lock()
			defer mu.Unlock()
			msg, e := manage(r.Context(), r.PostForm, d)
			if e != nil {
				d["Error"] = e.Error()
			} else {
				d["Result"] = msg
			}
		}
		installed := map[string]int64{}
		for _, id := range services {
			if s, e := current(id); e == nil {
				installed[id] = s.Version
			}
		}
		d["Installed"] = installed
		d["Products"] = services
		d["Running"] = manager.versions()
		marks := map[string]bool{}
		for _, id := range services {
			marks[id] = enabled(id)
		}
		d["Auto"] = marks
		d["Prepare"] = canPrepare()
		d["Updates"] = latest.Load()
		d["Checks"] = checks()
		d["Plan"] = plan
		if e := page.Execute(w, d); e != nil {
			log.Print(e)
		}
	})
	fmt.Printf("http://%s/\nSetup token: %s\n", host, secret)
	go func() {
		<-ctx.Done()
		grace, finish := context.WithTimeout(context.Background(), 45*time.Second)
		defer finish()
		_ = srv.Shutdown(grace)
	}()
	err := srv.ListenAndServe()
	cancel()
	<-stopped
	if !errors.Is(err, http.ErrServerClosed) {
		check(err)
	}
}
