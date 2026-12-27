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
blockquote{margin:0;padding-left:12px;border-left:4px solid #4e5058}.bs{display:flex;flex-wrap:wrap;gap:8px;margin-top:14px}
.b{background:#3a3b42;color:#fff;border-radius:8px;padding:6px 14px;font-size:14px}</style>
{{range .}}<div class="n"># {{.Channel}}</div>{{range .Messages}}<div class="m"><img src="{{$.Avatar}}"><div class="w">
<div class="h"><b>horizon</b><span class="app">APP</span><time>{{.At}}</time></div>{{.Body}}</div></div>{{end}}{{end}}`

var (
	stampMark = regexp.MustCompile(`&lt;t:(\d+):([fRt])&gt;`)
	boldMark  = regexp.MustCompile(`\*\*(.+?)\*\*`)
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
			s = escaped.ReplaceAllString(boldMark.ReplaceAllString(s, "<b>$1</b>"), "$1")
			s = strings.ReplaceAll(s, "\x01", `<span class="at">@alex</span>`)
			if quote, ok := strings.CutPrefix(s, "&gt; "); ok {
				s = "<blockquote>" + quote + "</blockquote>"
			}
			if head, ok := strings.CutPrefix(s, "## "); ok {
				first, rest, _ := strings.Cut(head, "\n")
				s = "<h2>" + first + "</h2>" + rest
			}
			b.WriteString("<div>" + strings.ReplaceAll(s, "\n", "<br>") + "</div>")
		}
	}
	return b.String()
}

func TestPictures(t *testing.T) {
	dir := cmp.Or(os.Getenv("HORIZON_PICTURES"), t.TempDir())
	texts := map[string]struct{ ago, later, loud, quiet, node, nodeHint, disk, disk2, diskHint string }{
		"en": {"%d minutes ago", "outages, 23 minutes later", "outages", "warnings", "Node worker-3 does not answer", "11 pods ran on it. They start on other nodes in about 5 minutes.",
			"Volume data-shop-0 is 91 % full", "Volume data-shop-1 is 88 % full", "At this pace it is full in 2 days."},
		"ru": {"%d минут назад", "аварии, через 23 минуты", "аварии", "предупреждения", "Нода worker-3 не отвечает", "Её 11 подов поднимутся на других нодах минут через 5.",
			"Том data-shop-0 заполнен на 91 %", "Том data-shop-1 заполнен на 88 %", "С такой скоростью он заполнится за 2 дня."},
	}
	start := time.Date(2026, 1, 2, 14, 3, 0, 0, time.UTC)
	for name, x := range texts {
		l := languages[name]
		mk := func(status, severity, title, hint string) alert {
			return alert{Status: status, Labels: map[string]string{"severity": severity}, Start: start, Fingerprint: title, Annotations: map[string]string{
				"summary": title, "description": hint, "runbook_url": "https://example.org/r", "dashboard_url": "https://example.org/d"}}
		}
		node, disks := &card{ID: "a", Critical: true}, &card{ID: "b", Silence: "s", Until: start.Add(time.Hour)}
		node.update(notification{Alerts: []alert{mk("firing", "critical", x.node, x.nodeHint)}})
		disks.update(notification{Alerts: []alert{mk("firing", "warning", x.disk, x.diskHint), mk("firing", "warning", x.disk2, x.diskHint)}})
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
			{x.loud, []shownMessage{show(start, render(node, l, "1"))}},
			{x.later, []shownMessage{show(start, render(&over, l, "")),
				show(over.End, note(fmt.Sprintf(l.over, plain(x.node, 200), l.duration(over.End.Sub(start))), ""))}},
			{x.quiet, []shownMessage{show(start, render(disks, l, ""))}},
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
