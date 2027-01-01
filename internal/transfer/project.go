package transfer

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

func (m *merger) insert(n string) error {
	t := m.tables[n]
	if t.Rows == 0 {
		return nil
	}
	// The destination schema, not the sender, determines foreign keys.
	fk := map[string]string{}
	rows, err := m.Query(m.Context, `SELECT a.attname,d.relname FROM pg_constraint k
 JOIN pg_attribute a ON a.attrelid=k.conrelid AND a.attnum=k.conkey[1]
 JOIN pg_class d ON d.oid=k.confrelid
 WHERE k.conrelid=('public.'||$1)::regclass AND k.contype='f' AND cardinality(k.conkey)=1`, n)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k, d string
		if err = rows.Scan(&k, &d); err != nil {
			rows.Close()
			return err
		}
		if d == "messenger_keys" {
			d = "users"
		}
		if !m.ids[d] {
			rows.Close()
			return fmt.Errorf("unhandled relationship %s", d)
		}
		fk[k] = d
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if m.ids[n] {
		fk["id"] = n
	}
	cols := t.Columns
	if n == "messenger_keys" && cols[len(cols)-1] != "vault_uid" {
		cols = append(cols, "vault_uid")
	}
	var sel []string
	for _, k := range cols {
		raw := "s." + quoted([]string{k})
		value := raw
		if d, ok := fk[k]; ok {
			value = "pg_temp.mid('" + d + "'," + raw + ")"
		}
		switch n + "." + k {
		case "view_deltas.tid":
			value = "pg_temp.mid('topics',s.tid)"
		case "topics.answer", "channels.pin":
			value = "NULL"
		case "users.role":
			value = "CASE WHEN s.role IN ('admin','mod') THEN 'member' ELSE s.role END"
		case "users.avatar":
			value = "CASE WHEN s.avatar>14 THEN pg_temp.mid('portraits',s.avatar) ELSE s.avatar END"
		case "users.sso_peer", "users.sso_grant", "users.sso_sub", "users.sso_sync", "users.sso_reverse":
			value = "DEFAULT"
		case "cases.assignee", "reports.assignee":
			value = "NULL"
		case "attributes.required":
			value = "false"
		case "ai_person.consent":
			value = "'{}'::text[]"
		case "ai_person.accepted":
			value = "''"
		case "ai_person.presence":
			value = "'hidden'"
		case "sanctions.revoked":
			value = "CASE WHEN s.kind='network' THEN coalesce(s.revoked,now()) ELSE s.revoked END"
		case "teams.price":
			value = "''"
		case "messenger_keys.vault_uid":
			value = "coalesce(s.vault_uid,s.uid)"
		case "participants.first_sealed":
			value = "coalesce((SELECT pg_temp.mid('room_posts',p.id) FROM b_room_posts p WHERE p.room=s.room AND p.id<=s.first_sealed ORDER BY p.id DESC LIMIT 1),0)"
		case "rooms.seal_id":
			value = "CASE WHEN EXISTS(SELECT FROM rooms z WHERE z.seal_id=s.seal_id) THEN gen_random_uuid() ELSE s.seal_id END"
		case "social.except_ids":
			value = "ARRAY(SELECT pg_temp.mid('users',u) FROM unnest(s.except_ids) AS u)"
		case "posts.object_key", "media.object_key":
			value = "NULL"
		}
		sel = append(sel, value)
	}
	var columns, projection []string
	for i, col := range cols {
		if sel[i] != "DEFAULT" {
			columns = append(columns, col)
			projection = append(projection, sel[i])
		}
	}
	tag, err := m.Exec(m.Context, "INSERT INTO public."+n+" ("+quoted(columns)+") OVERRIDING SYSTEM VALUE SELECT "+strings.Join(projection, ",")+" FROM pg_temp.b_"+n+" s")
	if err != nil {
		return err
	}
	if tag.RowsAffected() != t.Rows {
		return damaged
	}
	m.result.Imported += tag.RowsAffected()
	return nil
}

// The archived originals and signed envelopes are never modified.
func (m *merger) remapText() error {
	// Preserve aliases already imported from other sites under isolated names.
	if err := m.exec(`CREATE TEMP TABLE old_sources ON COMMIT DROP AS SELECT source, 'merged_'||replace(gen_random_uuid()::text,'-','') dest FROM (SELECT DISTINCT source FROM b_legacy UNION SELECT DISTINCT source FROM b_legacy_source) q`); err != nil {
		return err
	}
	aliases := map[string]string{}
	rows, err := m.Query(m.Context, "SELECT source,dest FROM old_sources")
	if err != nil {
		return err
	}
	for rows.Next() {
		var key, val string
		if err = rows.Scan(&key, &val); err != nil {
			rows.Close()
			return err
		}
		aliases[key] = val
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = m.exec("ALTER TABLE b_reviews ADD COLUMN row_id bigint GENERATED ALWAYS AS IDENTITY; CREATE UNIQUE INDEX ON b_reviews(row_id)"); err != nil {
		return err
	}
	for _, target := range [][3]string{{"posts", "id", "body"}, {"revisions", "id", "body"}, {"social", "id", "body"}, {"social_comments", "id", "body"}, {"case_notes", "id", "body"}, {"incognito_notes", "id", "body"}, {"users", "id", "bio"}, {"users", "id", "signature"}, {"releases", "id", "notes"}, {"reviews", "row_id", "body"}} {
		table, key, col := target[0], target[1], target[2]
		var last int64
		for {
			rows, e := m.Query(m.Context, "SELECT "+key+","+col+" FROM b_"+table+" WHERE "+key+">$1 AND "+col+` ~* '(/(u|t|p|ref|members|threads|posts|asset|avatar|image|media|play)/|/(messages|rooms|chat|social)\?|\[(quote|user|mention)|viewtopic\.php|memberlist\.php|/goto/post\?)' ORDER BY `+key+" LIMIT 256", last)
			if e != nil {
				return e
			}
			page := map[int64]string{}
			for rows.Next() {
				var old string
				if e = rows.Scan(&last, &old); e != nil {
					rows.Close()
					return e
				}
				page[last] = old
			}
			if e = rows.Err(); e != nil {
				return e
			}
			batch := &pgx.Batch{}
			extra := map[string]string{}
			for k, old := range page {
				v := old
				v = siteLink.ReplaceAllStringFunc(v, func(link string) string {
					if e != nil {
						return link
					}
					if dest, ok := extra[link]; ok {
						return dest
					}
					var dest string
					dest, e = m.translate(link, aliases)
					if len(extra) < 4096 {
						extra[link] = dest
					}
					return dest
				})
				if e != nil {
					return e
				}
				v = refsAt(m.src, v, m.origin)
				if v != old {
					batch.Queue("UPDATE b_"+table+" SET "+col+"=$1 WHERE "+key+"=$2", v, k)
				}
			}
			if batch.Len() > 0 {
				if e = m.SendBatch(m.Context, batch).Close(); e != nil {
					return e
				}
			}
			if len(page) < 256 {
				break
			}
		}
	}
	return nil
}

var siteLink = regexp.MustCompile(`(?i)(?:https?:)?//[^\s\]\[()<>"']+|/ref/([a-zA-Z0-9_-]{1,48})/(user|post|topic)/([0-9]+)|(/asset/|/image/|/avatar/|/media/|/social\?entry=|/messages\?to=|/rooms\?id=|/chat\?room=)([0-9]+)\b|/play/([0-9a-f-]{36})\b`)
var routeEntity = map[string]string{"/asset/": "assets", "/image/": "posts", "/avatar/": "portraits", "/media/": "media", "/social?entry=": "social", "/messages?to=": "users", "/rooms?id=": "rooms", "/chat?room=": "channels"}

func (m *merger) translate(raw string, aliases map[string]string) (string, error) {
	link := raw
	if m.origin != "" {
		link = strings.TrimPrefix(link, strings.TrimRight(m.origin, "/")+"/")
		if link != raw {
			link = "/" + link
		}
	}
	f := siteLink.FindStringSubmatch(link)
	if f == nil || !strings.HasPrefix(link, f[0]) {
		return raw, nil
	}
	suffix := link[len(f[0]):]
	if f[1] != "" {
		if name := aliases[f[1]]; name != "" {
			return "/ref/" + name + "/" + f[2] + "/" + f[3] + suffix, nil
		}
		return raw, nil
	}
	var dest string
	var err error
	if f[6] != "" {
		err = m.QueryRow(m.Context, "SELECT coalesce((SELECT destination::text FROM recording_map WHERE original::text=$1),'unavailable')", strings.ToLower(f[6])).Scan(&dest)
		return "/play/" + dest + suffix, err
	}
	if entity := routeEntity[f[4]]; entity != "" {
		old, e := strconv.ParseInt(f[5], 10, 64)
		if e != nil {
			return raw, nil
		}
		err = m.QueryRow(m.Context, "SELECT coalesce((SELECT destination FROM idmap WHERE entity=$1 AND original=$2),0)::text", entity, old).Scan(&dest)
		return f[4] + dest + suffix, err
	}
	return raw, nil
}

func (m *merger) finish() error {
	if err := m.exec(`UPDATE topics d SET answer=pg_temp.mid('posts',s.answer) FROM b_topics s WHERE d.id=pg_temp.mid('topics',s.id) AND s.answer IS NOT NULL;
 UPDATE channels d SET pin=pg_temp.mid('chat_lines',s.pin) FROM b_channels s WHERE d.id=pg_temp.mid('channels',s.id) AND s.pin IS NOT NULL;
 INSERT INTO legacy_source SELECT n.dest,l.kind,l.old_id,l.original FROM b_legacy_source l JOIN old_sources n USING(source);
 INSERT INTO legacy SELECT n.dest,l.kind,l.old_id,i.destination FROM b_legacy l JOIN old_sources n USING(source) JOIN idmap i ON i.original=l.new_id AND i.entity=CASE l.kind WHEN 'user' THEN 'users' WHEN 'topic' THEN 'topics' WHEN 'category' THEN 'categories' WHEN 'post' THEN 'posts' WHEN 'profile' THEN 'social' WHEN 'comment' THEN 'social_comments' END;
 CREATE TEMP TABLE import_realm ON COMMIT DROP AS SELECT gen_random_uuid() AS realm;
 INSERT INTO wire_readers SELECT n.dest,pg_temp.mid('users',r.uid),r.original FROM b_wire_readers r JOIN b_realms n USING(realm);
 INSERT INTO wire_readers SELECT realm,pg_temp.mid('users',uid),uid FROM b_messenger_keys CROSS JOIN import_realm;
 UPDATE config SET revision=revision+1`); err != nil {
		return err
	}
	if err := m.exec(`INSERT INTO legacy SELECT $1,CASE entity WHEN 'users' THEN 'user' WHEN 'topics' THEN 'topic' WHEN 'posts' THEN 'post' WHEN 'categories' THEN 'category' WHEN 'social' THEN 'profile' WHEN 'social_comments' THEN 'comment' END,original,destination FROM idmap WHERE entity IN ('users','topics','posts','categories','social','social_comments')`, m.src); err != nil {
		return err
	}
	for _, item := range [][4]string{
		{"mail", "s.sender", "'dm:'||least(s.sender,s.recipient)||':'||greatest(s.sender,s.recipient)", ""},
		{"room_posts", "s.uid", "'group:'||room.seal_id::text", " JOIN b_rooms room ON room.id=s.room "},
		{"chat_lines", "s.uid", "'chat:'||s.channel||':'||coalesce(s.reply,0)", ""},
	} {
		n := item[0]
		if err := m.exec("INSERT INTO wire_messages SELECT '" + n + "',pg_temp.mid('" + n + "',s.id),CASE WHEN old.realm IS NULL THEN fresh.realm ELSE mapped.dest END,coalesce(old.sender," + item[1] + "),coalesce(old.scope," + item[2] + ") FROM b_" + n + " s " + item[3] + " CROSS JOIN import_realm fresh LEFT JOIN b_wire_messages old ON old.entity='" + n + "' AND old.message=s.id LEFT JOIN b_realms mapped ON mapped.realm=old.realm WHERE s.sealed"); err != nil {
			return err
		}
	}
	return nil
}
