package catalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const MaxPackage = 4 << 20

var packageID = regexp.MustCompile("^[a-z][a-z0-9-]{0,39}$")

// A bundle is data, not an archive. No downloaded path is extracted on the host.
type Bundle struct {
	API               int
	Revision          int64
	Kind              string
	Targets, Requires []string
	ID                string
	Files             map[string][]byte
}

func (i Item) Supports(product string) bool {
	return i.Revision > 0 && slices.Contains(i.Targets, product) && (i.Kind == "plugin" || i.Kind == "style")
}

func (x Index) Validate() error {
	seen := map[string]uint8{}
	var visit func(Item) error
	visit = func(i Item) error {
		if seen[i.ID] == 1 {
			return invalid
		}
		if seen[i.ID] == 2 {
			return nil
		}
		seen[i.ID] = 1
		if !packageID.MatchString(i.ID) || i.Revision < 1 || len(i.Targets) == 0 || i.File != i.ID+".broka" || i.Bytes > MaxPackage || i.Name == "" || i.English == "" || len(i.Requires) > 32 {
			return invalid
		}
		for _, t := range i.Targets {
			if !(t == "forum" || x.Version > 0 && x.Version < 19 && t == "messenger" || x.Version < 16 && t == "blog") || !i.Supports(t) {
				return invalid
			}
			for _, dep := range i.Requires {
				j, ok := x.Find(dep)
				if !ok || !j.Supports(t) || visit(j) != nil {
					return invalid
				}
			}
		}
		seen[i.ID] = 2
		return nil
	}
	for _, i := range x.Items {
		if i.Kind == "runtime" {
			if (i.ID != "forum-engine" && (x.Version >= 16 || i.ID != "blog-engine")) || i.File != i.ID+"-linux-amd64" || i.Revision != 0 || i.Engine {
				return invalid
			}
			continue
		}
		if i.Engine && i.Kind != "plugin" {
			return invalid
		}
		if i.Kind != "program" && i.Revision != 0 && visit(i) != nil {
			return invalid
		}
	}
	return nil
}

var Types = map[string]string{
	".txt": "text/plain; charset=utf-8", ".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8",
	".woff2": "font/woff2", ".webp": "image/webp", ".png": "image/png", ".jpg": "image/jpeg",
}

func (i Item) Unpack(payload []byte) (Bundle, error) {
	var b Bundle
	if len(payload) > MaxPackage || json.Unmarshal(payload, &b) != nil || b.API != 1 || b.ID != i.ID || b.Revision != i.Revision || b.Kind != i.Kind || !slices.Equal(b.Targets, i.Targets) || !slices.Equal(b.Requires, i.Requires) || len(b.Files) < 1 || len(b.Files) > 80 {
		return Bundle{}, invalid
	}
	for name, data := range b.Files {
		if !safe.MatchString(name) || len(data) == 0 {
			return Bundle{}, invalid
		}
		switch name {
		case "blog.html":
			if i.Supports("blog") && i.Kind == "plugin" {
				continue
			}
			return Bundle{}, invalid
		case "messenger.html":
			if !i.Supports("messenger") || i.Kind != "plugin" {
				return Bundle{}, invalid
			}
		case "server.lua", "page.html", "queries.json", "forum.html", "shared.html", "policy.json", "rules.json":
			if i.Kind != "plugin" {
				return Bundle{}, invalid
			}
		default:
			if Types[filepath.Ext(name)] == "" {
				return Bundle{}, invalid
			}
		}
	}
	if i.Kind == "style" && len(b.Files["style.css"]) == 0 {
		return Bundle{}, invalid
	}
	return b, nil
}

// Build reads only flat, explicitly listed files in a package's own directory.
func Build(root string) ([]Item, map[string][]byte, error) {
	var list []Item
	out := map[string][]byte{}
	for _, kind := range []string{"style", "plugin"} {
		base := filepath.Join(root, kind+"s")
		dirs, e := os.ReadDir(base)
		if e != nil {
			return nil, nil, e
		}
		for _, d := range dirs {
			if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
				continue
			}
			dir := filepath.Join(base, d.Name())
			var m struct {
				Item
				Files []string
			}
			manifest := filepath.Join(dir, "package.json")
			info, err := os.Lstat(manifest)
			if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
				return nil, nil, invalid
			}
			raw, e := os.ReadFile(manifest)
			if e != nil {
				return nil, nil, e
			}
			if json.Unmarshal(raw, &m) != nil || !packageID.MatchString(m.ID) || m.ID != d.Name() || m.Kind != kind || m.Revision < 1 {
				return nil, nil, invalid
			}
			if _, exists := out[m.ID]; exists || len(list) >= 190 || len(m.Files) > 80 {
				return nil, nil, invalid
			}
			m.File = m.ID + ".broka"
			var total int64
			b := Bundle{API: 1, ID: m.ID, Files: map[string][]byte{}, Revision: m.Revision, Kind: m.Kind, Targets: m.Targets, Requires: m.Requires}
			for _, f := range m.Files {
				if !safe.MatchString(f) || b.Files[f] != nil {
					return nil, nil, invalid
				}
				path := filepath.Join(dir, f)
				info, err := os.Lstat(path)
				if err != nil || !info.Mode().IsRegular() || info.Size() > MaxPackage {
					return nil, nil, invalid
				}
				total += info.Size()
				if total > MaxPackage {
					return nil, nil, invalid
				}
				b.Files[f], e = os.ReadFile(path)
				if e != nil {
					return nil, nil, e
				}
			}
			encoded, e := json.Marshal(b)
			if e != nil {
				return nil, nil, e
			}
			if _, e = m.Unpack(encoded); e != nil {
				return nil, nil, e
			}
			out[m.ID] = encoded
			list = append(list, m.Item)
		}
	}
	if len(list) == 0 {
		return nil, nil, invalid
	}
	return list, out, (Index{Items: list}).Validate()
}
