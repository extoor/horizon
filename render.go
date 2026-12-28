package main

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	red    = 0xed4245
	yellow = 0xf0b232
	green  = 0x23a55a
	grey   = 0x80848e
	blue   = 0x5865f2

	typeRow, typeButton, typeText, typeSeparator, typeContainer = 1, 2, 10, 14, 17
	styleGrey, styleLink                                        = 2, 5

	flagEphemeral, flagSilent, flagComponents = 1 << 6, 1 << 12, 1 << 15
	shown                                     = 8    // alerts listed on a card, all of them (up to maxKept) when they only inform
	room                                      = 3600 // characters of a card, the limit of Discord is 4000; the rest is for times and headings
)

// component is a part of a Discord message ("Components V2").
type component struct {
	Type       int         `json:"type"`
	Content    string      `json:"content,omitempty"`
	Accent     int         `json:"accent_color,omitempty"`
	Components []component `json:"components,omitempty"`
	Style      int         `json:"style,omitempty"`
	Label      string      `json:"label,omitempty"`
	URL        string      `json:"url,omitempty"`
	CustomID   string      `json:"custom_id,omitempty"`
}

type mentions struct {
	Parse []string `json:"parse"`
	Users []string `json:"users,omitempty"`
}

type message struct {
	Flags      int         `json:"flags,omitempty"`
	Components []component `json:"components"`
	Mentions   mentions    `json:"allowed_mentions"`
}

func text(s string) component { return component{Type: typeText, Content: s} }

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

var markdown = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`", "|", `\|`, ">", `\>`, "<", `\<`,
	"#", `\#`, "[", `\[`, "]", `\]`, "@", "@\u200b", "\r", "", "\n", " ")

// plain makes text from an alert safe: no formatting, no mentions, one line.
func plain(s string, n int) string { return markdown.Replace(cut(strings.TrimSpace(s), n)) }

func stamp(t time.Time, style string) string { return fmt.Sprintf("<t:%d:%s>", t.Unix(), style) }

func link(label, address string) (component, bool) {
	u, err := url.Parse(address)
	ok := err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && len(address) <= 512
	return component{Type: typeButton, Style: styleLink, Label: label, URL: address}, ok
}

func links(a alert, l *language) (row []component) {
	for _, x := range []struct{ label, address string }{{l.runbook, a.Annotations["runbook_url"]}, {l.dashboard, a.Annotations["dashboard_url"]}} {
		if b, ok := link(x.label, x.address); ok {
			row = append(row, b)
		}
	}
	return row
}

func size(s string) int { return utf8.RuneCountInString(s) }

// clock is the style of a time: with the date when it is not from the last day.
func clock(ago time.Duration) string {
	if ago >= 20*time.Hour {
		return "f"
	}
	return "t"
}

// render draws a card as it is now. mention is the user to call, "" for none (an edit never calls anybody).
func render(c *card, l *language, now time.Time, mention string) message {
	if title := c.report(); title != "" {
		return report(c, l, title)
	}
	first := alert{}
	if len(c.Alerts) > 0 {
		first = c.Alerts[0]
	}
	color, sign := yellow, "🟡"
	switch {
	case c.Critical:
		color, sign = red, "🔴"
	case c.info():
		color, sign = blue, "🔵"
	}
	muted := c.Silence != ""
	switch {
	case !c.open():
		color, sign = green, "🟢"
	case muted:
		color = grey
	}
	known := l.texts[first.Labels["alertname"]]
	small := l.warning
	switch {
	case c.Critical:
		small = l.critical
	case c.info():
		small = l.info
	}
	past := ""
	if !c.open() {
		past = l.past
	}
	head := fmt.Sprintf("## %s %s%s", sign, past, plain(first.name(l), 200))
	if c.open() {
		body, numbers := known.hint, ""
		if d := strings.TrimSpace(first.Annotations["description"]); known.title == "" {
			body = d
		} else { // the first line has the numbers, the rest of the usual descriptions says what the hint says
			numbers, _, _ = strings.Cut(d, "\n")
		}
		if body != "" {
			head += "\n" + plain(body, 500)
		}
		if numbers != "" {
			small += " · " + plain(numbers, 400)
		}
	}
	parts := []component{text(head)}
	section := func(s string) { parts = append(parts, component{Type: typeSeparator}, text(s)) }
	if s := objects(c, l, room-size(head)-size(small)); s != "" {
		section(s)
	}
	if c.open() {
		since := fmt.Sprintf("🕑 "+l.since, stamp(c.Start, "R"), stamp(c.Start, clock(now.Sub(c.Start))))
		if muted {
			since += "\n" + fmt.Sprintf(l.muted, stamp(c.Until, "t"))
		}
		parts = append(parts, text(since))
	} else {
		style := clock(c.End.Sub(c.Start))
		times := stamp(c.Start, style)
		if c.End.Sub(c.Start) >= time.Minute {
			times += " – " + stamp(c.End, style)
		}
		parts = append(parts, text(fmt.Sprintf("🕑 "+l.lasted, l.duration(c.End.Sub(c.Start)), times)))
	}
	if c.open() {
		if mention != "" { // in the small print: the name of the alert stays the first thing the card and the phone show
			small += " · <@" + mention + ">"
		}
		row := links(first, l)
		button := func(label, id string) {
			row = append(row, component{Type: typeButton, Style: styleGrey, Label: label, CustomID: id + ":" + c.ID})
		}
		if muted {
			button("🔔 "+l.unmute, "unmute")
		} else {
			button("🔕 "+l.mute1, "mute1h")
			button("🔕 "+l.mute8, "mute8h")
		}
		parts = append(parts, component{Type: typeRow, Components: row}, text("-# "+small))
	}
	m := message{Flags: flagComponents, Mentions: mentions{Parse: []string{}}}
	if mention != "" {
		m.Mentions.Users = []string{mention}
	}
	if !c.Critical {
		m.Flags |= flagSilent
	}
	m.Components = append(m.Components, component{Type: typeContainer, Accent: color, Components: parts})
	return m
}

// report draws a card that only tells something: the summary of every alert is a line. It has no end and nothing to mute, so it
// looks the same after its alerts are over.
func report(c *card, l *language, title string) message {
	first := c.Alerts[0]
	head := "## 🔵 " + plain(title, 200)
	if d := first.Annotations["description"]; d != "" {
		head += "\n" + plain(d, 500)
	}
	lines := make([]string, 0, len(c.Alerts))
	for _, a := range c.Alerts {
		lines = append(lines, "• "+plain(cmp.Or(a.Annotations["summary"], a.name(l)), 200))
	}
	slices.Sort(lines)
	left := room - size(head)
	for i, s := range lines {
		if left -= size(s) + 1; left < 0 {
			lines = lines[:i]
			break
		}
	}
	if c.Total > len(lines) {
		lines = append(lines, fmt.Sprintf(l.more, c.Total-len(lines)))
	}
	parts := []component{text(head), {Type: typeSeparator}, text(strings.Join(lines, "\n")), text("🕑 " + stamp(c.Start, "f"))}
	if row := links(first, l); len(row) > 0 {
		parts = append(parts, component{Type: typeRow, Components: row})
	}
	return message{Flags: flagComponents | flagSilent, Mentions: mentions{Parse: []string{}},
		Components: []component{{Type: typeContainer, Accent: blue, Components: append(parts, text("-# "+l.told))}}}
}

var noTicks = strings.NewReplacer("`", "'", "\n", " ", "\r", "")

// objects lists what is broken now and what is over, in at most left characters.
func objects(c *card, l *language, left int) string {
	var now, done []string
	if len(c.Alerts) == 0 {
		return ""
	}
	main, limit, listed := c.Alerts[0].name(l), shown, 0
	if c.info() {
		limit = maxKept
	}
	for i, a := range c.Alerts {
		if i == limit {
			break
		}
		line := ""
		if ns, name, ok := strings.Cut(a.Object, "/"); ok {
			line = "`" + noTicks.Replace(name) + "`"
			if !strings.HasPrefix(name, ns) {
				line += " · " + plain(ns, 63)
			}
		} else if a.Object != "" {
			line = "`" + noTicks.Replace(a.Object) + "`"
		}
		if n := a.name(l); line == "" || n != main {
			line = strings.TrimSpace(line + " " + plain(n, 180))
		}
		if len(c.Alerts) == 1 && a.Object == "" {
			return "" // the headline says it all
		}
		list, mark := &now, "🟡 "
		if !c.open() || !a.firing() {
			list, mark = &done, "✅ "
		} else if a.critical() {
			mark = "🔴 "
		} else if a.info() {
			mark = "🔵 "
		}
		if len(c.Alerts) == 1 && c.open() {
			mark = "" // the headline has it
		}
		line = mark + line
		if !slices.Contains(*list, line) {
			if left -= size(line) + 1; left < 0 {
				break
			}
			*list = append(*list, line)
		}
		listed = i + 1
	}
	if len(now) > 0 && len(done) > 0 {
		now = append(append([]string{"**" + l.now + "**"}, now...), "**"+l.done+"**")
	}
	lines := append(now, done...)
	if c.Total > listed {
		lines = append(lines, fmt.Sprintf(l.more, c.Total-listed))
	}
	return strings.Join(lines, "\n")
}

// note is a card of one line: an edit makes no sound, so what must be heard comes as a message of its own.
func note(s, mention string, color int) message {
	m := message{Flags: flagComponents, Mentions: mentions{Parse: []string{}}}
	if mention != "" {
		s = "<@" + mention + "> " + s
		m.Mentions.Users = []string{mention}
	}
	m.Components = []component{{Type: typeContainer, Accent: color, Components: []component{text(s)}}}
	return m
}
