package transfer

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"regexp"
	"strings"

	_ "github.com/go-sql-driver/mysql"
)

var prefixRE = regexp.MustCompile(`^[A-Za-z0-9_]{0,40}$`)
var xmlTags = regexp.MustCompile(`<[^>]*>`)
var bb = regexp.MustCompile(`(?i)\[(/?)(b|i|u|s|code|quote)(?::[a-z0-9]+|=[^\]]+)?\]`)

func convert(s string, php bool) string {
	if php && (strings.HasPrefix(s, "<r>") || strings.HasPrefix(s, "<t>")) {
		s = html.UnescapeString(xmlTags.ReplaceAllString(strings.ReplaceAll(s, "<br/>", "\n"), ""))
	}
	return bb.ReplaceAllStringFunc(s, func(raw string) string {
		f := bb.FindStringSubmatch(raw)
		switch strings.ToLower(f[2]) {
		case "b":
			return "**"
		case "i":
			return "*"
		case "s":
			return "~~"
		case "code":
			return "\n\x60\x60\x60\n"
		case "quote":
			if f[1] == "" {
				return "\n> "
			}
			return "\n"
		}
		return ""
	})
}
func Export(ctx context.Context, dsn, kind, prefix string, out io.Writer) error {
	if !prefixRE.MatchString(prefix) {
		return fmt.Errorf("invalid table prefix")
	}
	const xf = ` FROM {p}thread t LEFT JOIN {p}user u ON u.user_id=t.user_id WHERE t.discussion_state='visible' AND t.discussion_type<>'redirect'`
	const pb = ` FROM {p}topics t LEFT JOIN {p}users u ON u.user_id=t.topic_poster WHERE t.topic_visibility=1 AND t.topic_moved_id=0`
	var queries []string
	switch kind {
	case "xenforo":
		if prefix == "" {
			prefix = "xf_"
		}
		queries = []string{
			"SELECT user_id,username,email,register_date FROM {p}user",
			"SELECT node_id,title FROM {p}node WHERE node_type_id='Forum'",
			"SELECT t.thread_id,t.title,t.node_id,COALESCE(u.user_id,0),t.post_date,t.view_count,NOT t.discussion_open,t.sticky" + xf,
			`SELECT p.post_id,p.thread_id,COALESCE(a.user_id,0),p.message,p.post_date,p.post_id=t.first_post_id FROM {p}post p JOIN {p}thread t ON t.thread_id=p.thread_id LEFT JOIN {p}user a ON a.user_id=p.user_id WHERE p.message_state='visible' AND t.discussion_state='visible' AND t.discussion_type<>'redirect'`,
			`SELECT p.profile_post_id,p.profile_user_id,COALESCE(a.user_id,0),p.message,p.post_date FROM {p}profile_post p JOIN {p}user w ON w.user_id=p.profile_user_id LEFT JOIN {p}user a ON a.user_id=p.user_id WHERE p.message_state='visible'`,
			`SELECT c.profile_post_comment_id,c.profile_post_id,COALESCE(a.user_id,0),c.message,c.comment_date FROM {p}profile_post_comment c JOIN {p}profile_post p ON p.profile_post_id=c.profile_post_id JOIN {p}user w ON w.user_id=p.profile_user_id LEFT JOIN {p}user a ON a.user_id=c.user_id WHERE p.message_state='visible' AND c.message_state='visible'`,
		}
	case "phpbb":
		if prefix == "" {
			prefix = "phpbb_"
		}
		queries = []string{
			"SELECT user_id,username,user_email,user_regdate FROM {p}users",
			"SELECT forum_id,forum_name FROM {p}forums WHERE forum_type=1",
			"SELECT t.topic_id,t.topic_title,t.forum_id,COALESCE(u.user_id,0),t.topic_time,t.topic_views,t.topic_status=1,t.topic_type>0" + pb,
			`SELECT p.post_id,p.topic_id,COALESCE(a.user_id,0),p.post_text,p.post_time,p.post_id=t.topic_first_post_id FROM {p}posts p JOIN {p}topics t ON t.topic_id=p.topic_id LEFT JOIN {p}users a ON a.user_id=p.poster_id WHERE p.post_visibility=1 AND t.topic_visibility=1 AND t.topic_moved_id=0`,
		}
	default:
		return fmt.Errorf("expected xenforo or phpbb")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	enc := json.NewEncoder(out)
	// Some archives reference deleted users. Only emit a non-login attribution
	// record when a visible discussion or post actually needs it.
	haveZeroUser := false
	for i, q := range queries {
		rows, err := tx.QueryContext(ctx, strings.ReplaceAll(q, "{p}", prefix))
		if err != nil {
			return err
		}
		for rows.Next() {
			v := Record{Kind: []string{"user", "category", "topic", "post", "profile", "comment"}[i]}
			switch i {
			case 0:
				err = rows.Scan(&v.ID, &v.Name, &v.Email, &v.Created)
			case 1:
				err = rows.Scan(&v.ID, &v.Name)
			case 2:
				err = rows.Scan(&v.ID, &v.Name, &v.Category, &v.User, &v.Created, &v.Views, &v.Locked, &v.Pinned)
			case 3:
				err = rows.Scan(&v.ID, &v.Topic, &v.User, &v.Body, &v.Created, &v.Root)
				v.Syntax = kind
			case 4:
				err = rows.Scan(&v.ID, &v.Wall, &v.User, &v.Body, &v.Created)
				v.Syntax = kind
			case 5:
				err = rows.Scan(&v.ID, &v.Parent, &v.User, &v.Body, &v.Created)
				v.Syntax = kind
			}
			if err != nil {
				rows.Close()
				return err
			}
			if kind == "phpbb" {
				v.Name = html.UnescapeString(v.Name)
			}
			if v.Kind == "user" && v.ID == 0 {
				haveZeroUser = true
			}
			if !haveZeroUser && i >= 2 && v.User == 0 {
				if err = enc.Encode(Record{Kind: "user", ID: 0, Name: "Guest-" + kind + "-" + prefix}); err != nil {
					rows.Close()
					return err
				}
				haveZeroUser = true
			}
			if err = enc.Encode(v); err != nil {
				rows.Close()
				return err
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows.Close()
	}
	return tx.Commit()
}
