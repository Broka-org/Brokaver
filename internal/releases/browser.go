// Package releases renders the signed GitHub catalogs inside a loopback installer.
package releases

import (
	"broka/internal/catalog"
	"context"
	_ "embed"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"sync"
	"time"
)

//go:embed browser.html
var html string

const Build = 18

type row struct {
	catalog.Item
	Version   int64
	Size, URL string
	Installed int64
}
type snapshot struct {
	Programs, Packages int64
	Rows               []row
	Checked            time.Time
	Mirror             bool
}
type Browser struct {
	mu      sync.Mutex
	last    snapshot
	attempt time.Time
	failed  bool
}

var page = template.Must(template.New("releases").Parse(html))

func (b *Browser) refresh(ctx context.Context, force bool) {
	if time.Since(b.attempt) < time.Minute || !force && !b.last.Checked.IsZero() && time.Since(b.last.Checked) < 30*time.Minute {
		return
	}
	b.attempt = time.Now()
	c, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	feeds, err := Official(c)
	programs, packages := feeds.Programs.Index, feeds.Packages.Index
	if err != nil || programs.Version < b.last.Programs || packages.Version < b.last.Packages {
		b.failed = true
		return
	}
	s := snapshot{Programs: programs.Version, Packages: packages.Version, Checked: time.Now().UTC(), Mirror: feeds.Programs.Source == Mirror}
	for _, channel := range []struct {
		name  string
		index catalog.Index
	}{{"Broka", programs}, {"Broka-Packages", packages}} {
		for _, i := range channel.index.Items {
			if (i.Kind == "program") != (channel.name == "Broka") {
				if s.Mirror {
					continue
				}
				b.failed = true
				return
			}
			size := fmt.Sprintf("%d KiB", (i.Bytes+1023)/1024)
			if i.Bytes >= 1<<20 {
				size = fmt.Sprintf("%.1f MiB", float64(i.Bytes)/(1<<20))
			}
			link := fmt.Sprintf("https://github.com/Broka-org/%s/releases/download/v%d/%s", channel.name, channel.index.Version, i.File)
			if s.Mirror {
				link = Mirror + "/" + i.File
			}
			s.Rows = append(s.Rows, row{Item: i, Version: channel.index.Version, Size: size, URL: link})
		}
	}
	b.last = s
	b.failed = false
}
func (b *Browser) Watch() {
	for {
		b.mu.Lock()
		b.refresh(context.Background(), false)
		b.mu.Unlock()
		time.Sleep(30 * time.Minute)
	}
}

// Serve is called after host and path checks. The browser never accepts a
// download source, access token or executable path from query parameters.
func (b *Browser) Serve(w http.ResponseWriter, r *http.Request, installed map[string]int64) {
	b.mu.Lock()
	b.refresh(r.Context(), r.URL.Query().Has("refresh"))
	s, failed := b.last, b.failed
	b.mu.Unlock()
	values := r.URL.Query()
	kind, product, query := values.Get("kind"), values.Get("product"), strings.TrimSpace(values.Get("q"))
	var rows []row
	for _, i := range s.Rows {
		if kind != "" && kind != i.Kind {
			continue
		}
		if product != "" && !i.Supports(product) && !(i.Kind == "program" && (i.ID == product || product == "forum" && i.ID == "broka")) {
			continue
		}
		if !strings.Contains(strings.ToLower(i.ID+" "+i.Name+" "+i.English), strings.ToLower(query)) {
			continue
		}
		i.Installed = installed[i.ID]
		rows = append(rows, i)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_ = page.Execute(w, map[string]any{"EN": values.Get("lang") == "en", "Programs": s.Programs, "Packages": s.Packages, "Rows": rows, "Failed": failed, "Mirror": s.Mirror, "Checked": s.Checked.Format("2006-01-02 15:04 UTC"), "Kind": kind, "Product": product, "Q": query})
}
