package transfer

import (
	"fmt"
	"html"
	"net/url"
	"os"
	"regexp"
	"strings"
)

// Match whole absolute URLs first. A path inside someone else's URL must
// never be rebound to an unrelated local account.
var bbref = regexp.MustCompile(`(?i)\[(user|mention)=["']?([0-9]+)["']?\]([^\[\]\n]{0,160})\[/(?:user|mention)\]|\[quote(?:=[^\]\n]{0,600})?\]|(?:(?:https?:)?//[^\s\]\[()<>"']+|/?(?:memberlist|viewtopic)\.php\?[^\s\]\[()<>"']+|/(?:members|threads|posts|u|p|t)/[^\s\]\[()<>"']+|/goto/post\?[^\s\]\[()<>"']+)`)
var quoteMeta = regexp.MustCompile(`(?i)\b(member|post|user_id|post_id)\s*[:=]\s*["']?([0-9]+)`)
var pathID = regexp.MustCompile(`(?i)^/(members|threads|posts|u|t|p)/(?:[^/]+\.)?([0-9]+)(?:/page-[0-9]+)?/?$`)
var postFragment = regexp.MustCompile(`(?i)^(?:post-|p)([0-9]+)$`)
var digits = regexp.MustCompile(`^[0-9]+$`)

func refs(source, text string) string {
	return refsAt(source, text, os.Getenv("BROKA_LEGACY_ORIGIN"))
}
func refsAt(source, text, origin string) string {
	origin = strings.TrimRight(origin, "/")
	link := func(kind, id string) string { return fmt.Sprintf("/ref/%s/%s/%s", source, kind, id) }
	return bbref.ReplaceAllStringFunc(text, func(raw string) string {
		lo := strings.ToLower(raw)
		if strings.HasPrefix(lo, "[quote") {
			var b strings.Builder
			b.WriteString("\n> ")
			for _, m := range quoteMeta.FindAllStringSubmatch(raw, 2) {
				kind := "user"
				if strings.HasPrefix(strings.ToLower(m[1]), "post") {
					kind = "post"
				}
				fmt.Fprintf(&b, "[%s #%s](%s) ", kind, m[2], link(kind, m[2]))
			}
			return b.String()
		}
		if strings.HasPrefix(lo, "[") {
			m := bbref.FindStringSubmatch(raw)
			name := strings.NewReplacer("(", "\\(", ")", "\\)", "\\", "\\\\").Replace(strings.TrimPrefix(m[3], "@"))
			return "[ @" + name + "](" + link("user", m[2]) + ")"
		}
		address := strings.TrimRight(raw, ".,!،؛")
		suffix := raw[len(address):]
		u, err := url.Parse(html.UnescapeString(address))
		if err != nil || u.User != nil {
			return raw
		}
		if u.Host != "" {
			base, e := url.Parse(origin)
			if e != nil || base.Host == "" || !strings.EqualFold(base.Host, u.Host) || u.Scheme != "" && !strings.EqualFold(u.Scheme, base.Scheme) {
				return raw
			}
			if base.Path != "" {
				if !strings.HasPrefix(u.Path, base.Path+"/") {
					return raw
				}
				u.Path = strings.TrimPrefix(u.Path, base.Path)
			}
		}
		q := u.Query()
		path := strings.ToLower(u.Path)
		kind, id := "", ""
		switch strings.TrimPrefix(path, "/") {
		case "memberlist.php":
			if q.Get("mode") == "viewprofile" {
				kind, id = "user", q.Get("u")
			}
		case "viewtopic.php":
			kind, id = "topic", q.Get("t")
			if q.Get("p") != "" {
				kind, id = "post", q.Get("p")
			}
		case "goto/post":
			kind, id = "post", q.Get("id")
		default:
			m := pathID.FindStringSubmatch(path)
			if len(m) == 0 {
				return raw
			}
			kind = map[string]string{"members": "user", "u": "user", "posts": "post", "p": "post", "threads": "topic", "t": "topic"}[m[1]]
			id = m[2]
		}
		if kind == "topic" || kind == "post" {
			if m := postFragment.FindStringSubmatch(u.Fragment); len(m) > 0 {
				kind, id = "post", m[1]
			}
		}
		if kind == "" || !digits.MatchString(id) {
			return raw
		}
		return link(kind, id) + suffix
	})
}
