package main

import (
	"cmp"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The pictures of the README: cards drawn by render, put into a page that looks like Discord (docs/pictures.sh).

const page = `<!doctype html><meta charset="utf-8"><style>*{box-sizing:border-box}
body{margin:0;background:#1a1a1e;color:#dbdee1;font:16px/1.375 "Helvetica Neue",Arial,sans-serif;padding:4px 20px 24px;width:640px}
.n{color:#949ba4;font-size:13px;font-weight:600;margin:20px 0 12px;border-bottom:1px solid #33343b;padding-bottom:6px}
.m{display:flex;gap:14px;margin-bottom:18px}.m img{width:40px;height:40px;border-radius:50%}.w{flex:1}
.h{margin-bottom:5px}.h b{color:#f2f3f5}.app{background:#5865f2;color:#fff;font-size:10px;font-weight:600;border-radius:4px;padding:1px 5px;margin:0 6px}
.h time{color:#949ba4;font-size:12px}.c{background:#242429;border:1px solid #33343b;border-left:4px solid;border-radius:8px;padding:14px 16px;margin-top:6px}
h2{font-size:20px;line-height:1.25;color:#f2f3f5;margin:0 0 6px}hr{border:0;border-top:1px solid #3c3d44;margin:12px 0}
.t{background:#35363d;border-radius:3px;padding:0 3px}.at{background:#3c4270;color:#c9cdfb;border-radius:3px;padding:0 2px}
.c>div+div{margin-top:8px}.s{color:#949ba4;font-size:12.5px;margin-top:12px!important}code{background:#1b1b1f;border:1px solid #3c3d44;border-radius:4px;padding:1px 5px;font:14px Menlo,monospace}.bs{display:flex;flex-wrap:wrap;gap:8px;margin-top:14px}
.b{background:#3a3b42;color:#fff;border-radius:8px;padding:6px 14px;font-size:14px}</style>
{{range .}}<div class="n"># {{.Channel}}</div>{{range .Messages}}<div class="m"><img src="{{$.Avatar}}"><div class="w">
<div class="h"><b>horizon</b><span class="app">APP</span><time>{{.At}}</time></div>{{.Body}}</div></div>{{end}}{{end}}`

var (
	stampMark = regexp.MustCompile(`&lt;t:(\d+):([fRt])&gt;`)
	boldMark  = regexp.MustCompile(`\*\*(.+?)\*\*`)
	codeMark  = regexp.MustCompile("`([^`]+)`")
	escaped   = regexp.MustCompile(`\\(.)`)
)

// discordHTML shows a message the way Discord does, for the markdown horizon uses.
func discordHTML(parts []component, now time.Time, ago string) string {
	var b strings.Builder
	for _, c := range parts {
		switch c.Type {
		case typeSeparator:
			b.WriteString("<hr>")
		case typeRow:
			b.WriteString(`<div class="bs">` + discordHTML(c.Components, now, ago) + "</div>")
		case typeButton:
			label := template.HTMLEscapeString(c.Label)
			if c.Style == styleLink {
				label += " ↗"
			}
			b.WriteString(`<span class="b">` + label + "</span>")
		case typeContainer:
			fmt.Fprintf(&b, `<div class="c" style="border-left-color:#%06x">%s</div>`, c.Accent, discordHTML(c.Components, now, ago))
		default:
			s := template.HTMLEscapeString(strings.ReplaceAll(c.Content, "<@1>", "\x01"))
			s = stampMark.ReplaceAllStringFunc(s, func(m string) string {
				p := stampMark.FindStringSubmatch(m)
				sec, _ := strconv.ParseInt(p[1], 10, 64)
				at := time.Unix(sec, 0).UTC()
				text := at.Format("15:04")
				switch p[2] {
				case "f":
					text = at.Format("02.01.2006 15:04")
				case "R":
					text = fmt.Sprintf(ago, int(now.Sub(at).Minutes()))
				}
				return `<span class="t">` + text + "</span>"
			})
			s = codeMark.ReplaceAllString(s, "<code>$1</code>")
			s = escaped.ReplaceAllString(boldMark.ReplaceAllString(s, "<b>$1</b>"), "$1")
			s = strings.ReplaceAll(s, "\x01", `<span class="at">@alex</span>`)
			if head, ok := strings.CutPrefix(s, "## "); ok {
				first, rest, _ := strings.Cut(head, "\n")
				s = "<h2>" + first + "</h2>" + rest
			}
			class := ""
			if small, ok := strings.CutPrefix(s, "-# "); ok {
				s, class = small, ` class="s"`
			}
			b.WriteString("<div" + class + ">" + strings.ReplaceAll(s, "\n", "<br>") + "</div>")
		}
	}
	return b.String()
}

func TestPictures(t *testing.T) {
	dir := cmp.Or(os.Getenv("HORIZON_PICTURES"), t.TempDir())
	// with lang=ru the names and hints come from texts/ru.txt
	texts := map[string]struct {
		ago, later, loud, quiet string
		report                  []string // headline, description, lines
	}{
		"en": {"%d minutes ago", "outages, 23 minutes later", "outages", "warnings",
			[]string{"Daily backups", "Errors: 0. Deleted: 4 copies, 1 GiB.", "database: newest copy 5 h old, 14 copies, 3 GiB", "files: newest copy 9 h old, 30 copies, 120 GiB", "mail: newest copy 7 h old, 7 copies, 18 GiB"}},
		"ru": {"%d минут назад", "аварии, через 23 минуты", "аварии", "предупреждения",
			[]string{"Ежедневный отчёт о бэкапах", "Ошибок: 0. Удалено копий: 4, освобождено 1 ГиБ.", "database: новейшей копии 5 ч, всего 14, 3 ГиБ", "files: новейшей копии 9 ч, всего 30, 120 ГиБ", "mail: новейшей копии 7 ч, всего 7, 18 ГиБ"}},
	}
	start := time.Date(2026, 1, 2, 14, 3, 0, 0, time.UTC)
	for name, x := range texts {
		l := languages[name]
		mk := func(status, name, summary, hint string, labels ...string) alert {
			a := alert{Status: status, Labels: map[string]string{"alertname": name}, Start: start, Fingerprint: fmt.Sprint(name, labels), Annotations: map[string]string{
				"summary": summary, "description": hint, "runbook_url": "https://example.org/r", "dashboard_url": "https://example.org/d"}}
			for i := 0; i < len(labels); i += 2 {
				a.Labels[labels[i]] = labels[i+1]
			}
			return a
		}
		volume := func(status, name string) alert {
			return mk(status, "KubePersistentVolumeFillingUp", "PersistentVolume is filling up.", "Only 9 % of the volume is free.",
				"severity", "warning", "namespace", "shop", "persistentvolumeclaim", name)
		}
		node, disks := &card{ID: "a", Critical: true}, &card{ID: "b", Silence: "s", Until: start.Add(time.Hour)}
		node.update(notification{Alerts: []alert{mk("firing", "NodeDown", "Node does not answer", "No answer for 5 minutes, 11 pods ran on it.",
			"severity", "critical", "node", "worker-3")}})
		disks.update(notification{Alerts: []alert{volume("firing", "database-0"), volume("firing", "database-1"), volume("resolved", "uploads")}})
		copies := &card{ID: "c"}
		var daily []alert
		for _, s := range x.report[2:] {
			a := mk("firing", "BackupReport", s, x.report[1], "severity", "info")
			a.Annotations = map[string]string{"summary": s, "description": x.report[1], "report": x.report[0]}
			daily = append(daily, a)
		}
		copies.update(notification{Alerts: daily})
		over := *node
		over.End = start.Add(23 * time.Minute)
		now := start.Add(8 * time.Minute)
		type shownMessage struct {
			At   string
			Body template.HTML
		}
		show := func(at time.Time, m message) shownMessage {
			return shownMessage{at.Format("15:04"), template.HTML(discordHTML(m.Components, now, x.ago))}
		}
		type channel struct {
			Channel  string
			Messages []shownMessage
		}
		data := pictures[channel]{
			{x.loud, []shownMessage{show(start, render(node, l, now, "1"))}},
			{x.later, []shownMessage{show(start, render(&over, l, now, "")),
				show(over.End, note(fmt.Sprintf(l.over, plain(node.Alerts[0].title(l), 200), l.duration(over.End.Sub(start))), "", green))}},
			{x.quiet, []shownMessage{show(start, render(disks, l, now, "")), show(start, render(copies, l, now, ""))}},
		}
		f, err := os.Create(filepath.Join(dir, "cards-"+name+".html"))
		if err != nil {
			t.Fatal(err)
		}
		if err := template.Must(template.New("").Parse(page)).Execute(f, data); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

type pictures[T any] []T

func (pictures[T]) Avatar() string { return "horizon.svg" }
