package main

import (
	"cmp"
	"fmt"
	"net/url"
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

// render draws a card. mention is the user to call, "" for none (an edit never calls anybody).
func render(c *card, l *language, mention string) message {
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
	title := plain(first.title(l), 200)
	if c.Total > 1 {
		title = fmt.Sprintf("%s (%s)", title, l.alerts(c.Total))
	}
	head := fmt.Sprintf("## %s %s\n", sign, title)
	if c.open() {
		head += fmt.Sprintf(l.since, stamp(c.Start, "f"), stamp(c.Start, "R"))
	} else {
		head += fmt.Sprintf(l.lasted, l.duration(c.End.Sub(c.Start)), stamp(c.Start, "t"), stamp(c.End, "t"))
	}
	parts := []component{text(head)}
	section := func(s string) { parts = append(parts, component{Type: typeSeparator}, text(s)) }
	if c.Total > 1 {
		var b strings.Builder
		for i, a := range c.Alerts {
			if i == shown {
				break
			}
			mark := "🟢"
			if a.firing() && a.critical() {
				mark = "🔴"
			} else if a.firing() {
				mark = "🟡"
			}
			fmt.Fprintf(&b, "%s %s\n", mark, plain(a.title(l), 180))
		}
		if c.Total > shown {
			fmt.Fprintf(&b, l.more, c.Total-shown)
		}
		section(strings.TrimSpace(b.String()))
	}
	if c.open() {
		known, d := l.texts[first.Labels["alertname"]], first.Annotations["description"]
		switch {
		case known.title == "" && d != "":
			section("> " + plain(d, 600))
		case known.title != "": // the original has the numbers
			small := "-# " + plain(cmp.Or(d, first.Annotations["summary"], first.Labels["alertname"]), 600)
			if known.hint != "" {
				small = "> " + plain(known.hint, 300) + "\n" + small
			}
			section(small)
		}
	}
	if muted && c.open() {
		section(fmt.Sprintf(l.muted, stamp(c.Until, "t")))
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
		parts = append(parts, component{Type: typeRow, Components: row})
	}
	m := message{Flags: flagComponents, Mentions: mentions{Parse: []string{}}}
	if mention != "" {
		// the first line is also what the phone shows
		m.Components = append(m.Components, text(fmt.Sprintf("<@%s> %s %s", mention, sign, title)))
		m.Mentions.Users = []string{mention}
	}
	if !c.Critical {
		m.Flags |= flagSilent
	}
	m.Components = append(m.Components, component{Type: typeContainer, Accent: color, Components: parts})
	return m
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
