package main

import (
	"broka/internal/catalog"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	syncatomic "sync/atomic"
	"syscall"
	"time"
)

type status struct {
	Version, Packages int64
	When              string
}

var latest syncatomic.Value

func refresh() {
	out := map[string]status{}
	for _, id := range services {
		s, err := current(id)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		receipt, err := releaseReceipt(ctx, &s)
		var index catalog.Index
		if err == nil {
			index, err = catalog.Decode(receipt, s.Key)
		}
		cancel()
		item, ok := index.Find(id)
		v := int64(0)
		if err == nil && ok && item.Kind == "program" && index.Version >= s.Version {
			v = index.Version
		}
		pkgs := s.Env["BROKA_PACKAGE_CATALOG"]
		if pkgs == "" {
			pkgs = catalog.PackageSourceFor(s.Source)
		}
		var pv int64
		if pkgs == s.Source {
			pv = v
		} else {
			c, release := context.WithTimeout(context.Background(), 25*time.Second)
			if x, e := catalog.Load(c, pkgs, s.Key); e == nil {
				pv = x.Version
			}
			release()
		}
		out[id] = status{v, pv, time.Now().UTC().Format(time.RFC3339)}
	}
	latest.Store(out)
}
func watch() {
	ticker := time.NewTicker(30 * time.Minute)
	defer ticker.Stop()
	for {
		refresh()
		<-ticker.C
	}
}
func checks() map[string]bool {
	out := map[string]bool{"Linux amd64": runtime.GOOS == "linux" && runtime.GOARCH == "amd64", "Non-root": os.Geteuid() != 0}
	for _, name := range []string{"pg_dump", "psql", "systemctl", "ufw", "apt-get"} {
		_, e := exec.LookPath(name)
		out[name] = e == nil
	}
	return out
}

// Host changes are an explicit, reviewable step. Never run the web UI as root.
//
//go:embed brokaver-prepare
var plan string

const helper = "/usr/local/sbin/brokaver-prepare"

func canPrepare() bool {
	if os.Geteuid() == 0 {
		return false
	}
	info, e := os.Lstat(helper)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Mode().Perm()&0111 == 0 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 || info.Size() != int64(len(plan)) {
		return false
	}
	b, e := os.ReadFile(helper)
	return e == nil && string(b) == plan
}

var denied = errors.New("operation rejected. Check permissions, source and version")

func verified(s state, id string) error {
	idx, e := catalog.Decode(s.Receipt, s.Key)
	item, ok := idx.Find(id)
	if e != nil || !ok || item.Kind != "program" || idx.Version != s.Version || s.File != filepath.Join(*target, fmt.Sprintf("%s-%d", id, s.Version)) {
		return denied
	}
	item.File = filepath.Base(s.File)
	if _, err := item.Get(context.Background(), *target); err != nil {
		return denied
	}
	return nil
}
func manage(parent context.Context, v url.Values, d map[string]any) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 30*time.Minute)
	defer cancel()
	id, op := v.Get("service"), v.Get("mode")
	if op == "pages" || strings.HasSuffix(op, "-page") {
		return pageAction(ctx, v, d)
	}
	switch op {
	case "prepare":
		if v.Get("approval") != "upgrade" || !canPrepare() {
			return "", denied
		}
		cmd := exec.CommandContext(ctx, "/usr/bin/sudo", "-n", helper)
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
		cmd.Stderr = os.Stderr
		if cmd.Run() != nil {
			return "", errors.New("preparation not completed. Review apt and service logs before retrying")
		}
		return "✓", nil
	case "install", "update":
		msg, e := apply(ctx, id, v, op == "update")
		if e == nil {
			go refresh()
		}
		return msg, e
	case "check":
		refresh()
		return "✓", nil
	}
	s, err := current(id)
	if known(id) && op == "stop" {
		return manager.control(id, op, s)
	}
	if err != nil || verified(s, id) != nil {
		return "", denied
	}
	switch op {
	case "start", "restart":
		return manager.control(id, op, s)
	case "preview", "commit", "discard", "merge-preview", "merge-apply", "merge-snapshot":
		if id != "broka" {
			return "", denied
		}
		return migrate(ctx, s, v, d)
	case "packages", "install-item", "remove-item", "enable-item", "disable-item":
		args := []string{"packages"}
		if op != "packages" {
			args = append(args, strings.TrimSuffix(op, "-item"), v.Get("item"), v.Get("digest"))
		}
		cmd := exec.CommandContext(ctx, s.File, args...)
		cmd.Env = env(s)
		b, e := cmd.Output()
		if e != nil {
			return "", denied
		}
		if op == "packages" {
			var listing struct {
				Items []struct {
					catalog.Item
					Installed int64
					Disabled  bool
				}
				Online bool
			}
			if json.Unmarshal(b, &listing) != nil {
				return "", denied
			}
			d["Catalog"] = listing
			d["Chosen"] = id
			return "", nil
		}
		return id + " / " + v.Get("item") + " ✓", nil
	}
	return "", denied
}

var sourcePattern = regexp.MustCompile("^[A-Za-z0-9_-]{1,48}$")

func migrate(ctx context.Context, s state, v url.Values, d map[string]any) (string, error) {
	src, op := v.Get("namespace"), v.Get("mode")
	if !sourcePattern.MatchString(src) {
		return "", denied
	}
	lock, e := os.OpenFile(filepath.Join(*target, ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return "", denied
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return "", errors.New("busy")
	}
	file := filepath.Join(*target, "migration-"+src+".jsonl")
	if op == "discard" {
		_ = os.Remove(file + ".review")
		if os.Remove(file) != nil {
			return "", denied
		}
		return "✓", nil
	}
	idx, e := catalog.Decode(s.Receipt, s.Key)
	item, ok := idx.Find("convert")
	if e != nil || !ok || item.Kind != "program" {
		return "", denied
	}
	path := filepath.Join(*target, fmt.Sprintf("convert-%d", idx.Version))
	local := item
	local.File = filepath.Base(path)
	if _, e = local.Get(ctx, *target); e != nil {
		data, e := item.Get(ctx, s.Source)
		if e != nil || atomic(path, data, 0700) != nil {
			return "", denied
		}
	}
	if op == "merge-snapshot" {
		if s.Version < 20 {
			return "", denied
		}
		base := filepath.Join(*target, "merge-"+src)
		cmd := exec.CommandContext(ctx, path, "-source", src, "-snapshot", "-archive", base, "-archive-key", base+".key")
		cmd.Env = []string{"BROKA_SOURCE_URL=" + s.Env["DATABASE_URL"], "BROKA_LEGACY_ORIGIN=" + s.Origin, "BROKA_SOURCE_OBJECTS=" + os.Getenv("BROKA_SOURCE_OBJECTS")}
		out, err := cmd.Output()
		if err != nil {
			return "", errors.New("snapshot failed, use a new name and verify the schema and source object mirror")
		}
		return string(out), nil
	}
	if op == "merge-preview" || op == "merge-apply" {
		return mergeArchive(ctx, path, item.SHA256, s, src, v, d)
	}
	origin := strings.TrimRight(strings.TrimSpace(v.Get("legacy_origin")), "/")
	if origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(origin) > 2048 {
			return "", errors.New("invalid legacy origin")
		}
	}
	staged, uploaded := d["exportPath"].(string)
	if uploaded {
		if op != "preview" || v.Get("format") != "jsonl" {
			return "", denied
		}
		if _, err := os.Lstat(file); !os.IsNotExist(err) {
			return "", errors.New("staging file exists. Review it or discard it before uploading again")
		}
	}
	if op == "preview" && v.Get("format") != "jsonl" {
		if v.Get("mysql") == "" {
			return "", denied
		}
		f, err := os.CreateTemp(*target, ".export-")
		if err != nil {
			return "", denied
		}
		defer os.Remove(f.Name())
		cmd := exec.CommandContext(ctx, path, "-export", v.Get("format"), "-prefix", v.Get("prefix"))
		cmd.Env = []string{"MYSQL_DSN=" + v.Get("mysql")}
		cmd.Stdout = f
		err = cmd.Run()
		if ce := f.Close(); err != nil || ce != nil || os.Rename(f.Name(), file) != nil {
			return "", errors.New("export failed")
		}
	}
	input := file
	if uploaded {
		input = staged
	}
	st, e := os.Lstat(input)
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		return "", errors.New("use a regular staging file with mode 0600")
	}
	f, e := os.Open(input)
	if e != nil {
		return "", denied
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return "", denied
	}
	digest := fmt.Sprintf("%x", h.Sum(nil))
	if _, e = f.Seek(0, 0); e != nil {
		return "", denied
	}
	args := []string{"-source", src}
	ticket := file + ".review"
	proof := digest + "\n" + item.SHA256 + "\n" + origin
	commit := op == "commit"
	if commit {
		b, e := os.ReadFile(ticket)
		if e != nil || proof != string(b) || digest != v.Get("digest") || v.Get("backup") != "yes" {
			return "", denied
		}
		args = append(args, "-apply")
	} else {
		os.Remove(ticket)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	for _, pair := range env(s) {
		if !strings.HasPrefix(pair, "BROKA_LEGACY_ORIGIN=") {
			cmd.Env = append(cmd.Env, pair)
		}
	}
	cmd.Env = append(cmd.Env, "BROKA_LEGACY_ORIGIN="+origin)
	cmd.Stdin = f
	out, e := cmd.CombinedOutput()
	if e != nil || !strings.HasPrefix(string(out), "commit=") {
		return "", errors.New("import failed. Verify the archive and database")
	}
	if !commit {
		if uploaded && os.Link(staged, file) != nil {
			return "", denied
		}
		d["Origin"] = origin
		if atomic(ticket, []byte(proof), 0600) != nil {
			return "", denied
		}
		d["Review"] = digest
		d["Name"] = src
	} else {
		os.Remove(ticket)
	}
	return string(out), nil
}

// The GUI only accepts a namespace inside the private installer root. Source
// DB passwords, key paths and arbitrary command arguments never come from HTTP.
func mergeArchive(ctx context.Context, path, converter string, s state, src string, v url.Values, d map[string]any) (string, error) {
	base := filepath.Join(*target, "merge-"+src)
	info, e := os.Lstat(base)
	if e != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 || s.Version < 20 {
		return "", errors.New("use a private Broka snapshot directory on version 20 or later")
	}
	args := []string{"-source", src, "-archive", base, "-archive-key", base + ".key"}
	ticket := base + ".review"
	apply := v.Get("mode") == "merge-apply"
	if apply {
		proof, e := os.ReadFile(ticket)
		if e != nil || v.Get("backup") != "yes" || string(proof) != converter+" "+v.Get("digest") {
			return "", denied
		}
		args = append(args, "-apply", "-review", v.Get("digest"))
	} else {
		_ = os.Remove(ticket)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"DATABASE_URL=" + s.Env["DATABASE_URL"], "BROKA_MFA_KEY=" + s.Env["BROKA_MFA_KEY"]}
	if st, err := os.Lstat(base + ".mfa"); err == nil {
		if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 128 {
			return "", denied
		}
		key, err := os.ReadFile(base + ".mfa")
		if err != nil {
			return "", denied
		}
		cmd.Env = append(cmd.Env, "BROKA_SOURCE_MFA_KEY="+strings.TrimSpace(string(key)))
	}
	out, e := cmd.Output()
	if e != nil {
		return "", errors.New("merge failed, check schema, archive, MFA key and current backup")
	}
	fields := strings.Fields(string(out))
	if len(fields) < 3 || !strings.HasPrefix(fields[1], "digest=") {
		return "", denied
	}
	digest := strings.TrimPrefix(fields[1], "digest=")
	if len(digest) != 64 {
		return "", denied
	}
	if !apply && !strings.Contains(string(out), "already=true") {
		if e = atomic(ticket, []byte(converter+" "+digest), 0600); e != nil {
			return "", denied
		}
		d["MergeDigest"], d["MergeSource"] = digest, src
	} else {
		_ = os.Remove(ticket)
	}
	return string(out), nil
}
