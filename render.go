package main

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	red    = 0xed4245
	yellow = 0xf0b232
	green  = 0x23a55a
	grey   = 0x80848e

	typeRow, typeButton, typeText, typeSeparator, typeContainer = 1, 2, 10, 14, 17
	styleGrey, styleLink                                        = 2, 5

	flagEphemeral, flagSilent, flagComponents = 1 << 6, 1 << 12, 1 << 15
	shown                                     = 8 // alerts listed on a card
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

// clock is the style of a time: with the date when it is not from the last day.
func clock(ago time.Duration) string {
	if ago >= 20*time.Hour {
		return "f"
	}
	return "t"
}

// render draws a card as it is now. mention is the user to call, "" for none (an edit never calls anybody).
func render(c *card, l *language, now time.Time, mention string) message {
	first := alert{}
	if len(c.Alerts) > 0 {
		first = c.Alerts[0]
	}
	color, sign := yellow, "🟡"
	if c.Critical {
		color, sign = red, "🔴"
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
	if c.Critical {
		small = l.critical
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
	if s := objects(c, l); s != "" {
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
		var row []component
		for _, x := range []struct{ label, address string }{{l.runbook, first.Annotations["runbook_url"]}, {l.dashboard, first.Annotations["dashboard_url"]}} {
			if b, ok := link(x.label, x.address); ok {
				row = append(row, b)
			}
		}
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
		// the first line is also what the phone shows
		m.Components = append(m.Components, text(fmt.Sprintf("<@%s> %s %s", mention, sign, cut(headline(c, l), 300))))
		m.Mentions.Users = []string{mention}
	}
	if !c.Critical {
		m.Flags |= flagSilent
	}
	m.Components = append(m.Components, component{Type: typeContainer, Accent: color, Components: parts})
	return m
}

// headline is the whole message in one line: what the phone shows.
func headline(c *card, l *language) string {
	s := ""
	if len(c.Alerts) > 0 {
		s = plain(c.Alerts[0].title(l), 200)
	}
	if c.Total > 1 {
		s = fmt.Sprintf("%s (%s)", s, l.alerts(c.Total))
	}
	return s
}

var noTicks = strings.NewReplacer("`", "'", "\n", " ", "\r", "")

// objects lists what is broken now and what is over.
func objects(c *card, l *language) string {
	var now, done []string
	if len(c.Alerts) == 0 {
		return ""
	}
	main := c.Alerts[0].name(l)
	for i, a := range c.Alerts {
		if i == shown {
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
		}
		if len(c.Alerts) == 1 && c.open() {
			mark = "" // the headline has it
		}
		if line = mark + line; !slices.Contains(*list, line) {
			*list = append(*list, line)
		}
	}
	if len(now) > 0 && len(done) > 0 {
		now = append(append([]string{"**" + l.now + "**"}, now...), "**"+l.done+"**")
	}
	lines := append(now, done...)
	if c.Total > shown {
		lines = append(lines, fmt.Sprintf(l.more, c.Total-shown))
	}
	return strings.Join(lines, "\n")
}

func note(s, mention string) message {
	m := message{Flags: flagComponents, Mentions: mentions{Parse: []string{}}}
	if mention != "" {
		s = "<@" + mention + "> " + s
		m.Mentions.Users = []string{mention}
	}
	m.Components = []component{text(s)}
	return m
}
