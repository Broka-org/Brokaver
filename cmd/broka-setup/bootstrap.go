package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"broka/internal/catalog"
	"broka/internal/releases"
)

// A moving GitHub tag can move again during installation. Fetch from a
// versioned URL first, then accept only byte-identical signed artifacts from
// the official mirror or the selected feed. Custom trust roots stay isolated.
func releaseFile(ctx context.Context, i catalog.Item, source, key string, version int64) ([]byte, error) {
	if key != catalog.DefaultKey || source != catalog.Programs && source != catalog.Packages && source != releases.Mirror {
		return i.Get(ctx, source)
	}
	base := catalog.Packages
	if i.Kind == "program" {
		base = catalog.Programs
	}
	versioned := strings.Replace(base, "/latest/download", "/download/v"+strconv.FormatInt(version, 10), 1)
	origins := []string{versioned, releases.Mirror, base}
	if source == releases.Mirror {
		origins[0], origins[1] = origins[1], origins[0]
	}
	for _, origin := range origins {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c, cancel := context.WithTimeout(ctx, 75*time.Second)
		b, e := i.Get(c, origin)
		cancel()
		if e == nil {
			return b, nil
		}
	}
	return nil, fmt.Errorf("cannot download or verify %s from the official channels", i.ID)
}

func selectedPackages(v url.Values) []string {
	var list []string
	if v.Get("messages") == "on" && v.Get("preset") != "*" {
		list = append(list, "messenger")
	}
	preset := v.Get("preset")
	if preset == "ai-suite" {
		return append(list, "modern", "ai-suite")
	}
	if preset != "" && preset != "plain" {
		list = append(list, preset)
	}
	if preset != "*" && (v.Get("ai_setup") == "on" || v.Get("ai_install") == "on") {
		list = append(list, "ai-suite")
	}
	return list
}

// Resolve the whole dependency graph and verify it before the first database
// operation. The child rechecks the original signed receipt and each hash.
// Only the bootstrap process is pointed at this temporary directory.
func stageSelection(ctx context.Context, dir string, feed releases.Feed, selection []string) error {
	idx, e := catalog.Decode(feed.Receipt, catalog.DefaultKey)
	if e != nil || idx.Version != feed.Index.Version {
		return errors.New("invalid package receipt")
	}
	if e = os.WriteFile(filepath.Join(dir, "catalog.json"), feed.Receipt, 0600); e != nil {
		return e
	}
	done := map[string]bool{}
	var size int64
	var resolve func(string) error
	resolve = func(id string) error {
		if done[id] {
			return nil
		}
		item, ok := idx.Find(id)
		if !ok || !(item.Supports("forum") || id == "forum-engine" && item.Kind == "runtime") {
			return errors.New("selected package unavailable in this release")
		}
		if item.Kind != "runtime" {
			size += item.Bytes
			if size > 32<<20 {
				return errors.New("package selection exceeds the installation limit")
			}
		}
		done[id] = true
		for _, dep := range item.Requires {
			if e := resolve(dep); e != nil {
				return e
			}
		}
		if item.Engine {
			if e := resolve("forum-engine"); e != nil {
				return e
			}
		}
		b, e := releaseFile(ctx, item, feed.Source, catalog.DefaultKey, idx.Version)
		if e != nil {
			return e
		}
		if item.Kind != "runtime" {
			if _, e = item.Unpack(b); e != nil {
				return fmt.Errorf("invalid package %s", id)
			}
		}
		return os.WriteFile(filepath.Join(dir, item.File), b, 0600)
	}
	for _, id := range selection {
		if id == "*" {
			for _, i := range idx.Items {
				if i.Supports("forum") {
					if e := resolve(i.ID); e != nil {
						return e
					}
				}
			}
		} else if e := resolve(id); e != nil {
			return e
		}
	}
	return nil
}
